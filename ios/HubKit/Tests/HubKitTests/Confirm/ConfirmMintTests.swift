import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// A mint on the phone with software keys (Go's vector's throwaway keys and receiver): the checks before Face ID, the
/// approval that makes a bundle the phone opens later and an envelope the receiver opens, the v2 decision, the floor,
/// the pattern, the receiver's trust step, and the refusals.
@Suite("Confirm: a mint")
struct ConfirmMintTests {
    let v: ConfirmVector
    let origin: HubOrigin
    let ref: PushConfirmRef
    let now: Date

    init() throws {
        v = try ConfirmVector.load()
        origin = try #require(HubOrigin(v.hub))
        ref = PushConfirmRef(origin: origin, id: "ntf_k3v7q2m9x4b8c1d5", device: "dAlice-iPhone-000001",
                             cap: String(repeating: "c", count: 43), module: v.module)
        now = Date(timeIntervalSince1970: TimeInterval(v.now + 42))
    }

    var record: DeviceKeyRecord {
        get throws {
            SoftwareDeviceKeyProvider.record(deviceID: ref.device, origin: origin, sign: try v.signKey(),
                                             agree: try v.agreeKey(), bundle: try v.bundleKey(), now: now)
        }
    }

    func keys() async throws -> UnlockedDeviceKeys {
        try await SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()).unlock(try record, reason: "test")
    }

    func signBundle() throws -> (Data) throws -> Data {
        let record = try record
        let provider = SoftwareDeviceKeyProvider(verifier: ApprovingVerifier())
        return { try provider.signBundle(record, $0) }
    }

    /// "Create a login on example.com?" with the vector's receiver, as vault writes it.
    func item(_ change: (inout ConfirmMint) -> Void = { _ in }) throws -> ConfirmItem {
        let login = v.login.item
        var mint = ConfirmMint(form: "add", values: ["login": "alice@example.com"],
                               generate: ["password": GenerateRule(length: 20, symbols: "basic", max: 32)],
                               bound: ["site": "https://example.com", "alias": "example.com"],
                               receiver: try #require(login.bundle?.receiver),
                               context: "{\"v\":1,\"req\":\"lr_7\",\"mode\":\"signup\"}")
        change(&mint)
        return ConfirmItem(id: "vault:lr_7", account: v.bundle.acc, person: v.bundle.person,
                           title: "Create a login on example.com?", lines: ["Through: Mac (Paseo)", "Agent: Shop helper"],
                           code: "4821", requires: ConfirmRequires.device, createdAt: login.createdAt,
                           expiresAt: login.expiresAt, mint: mint)
    }

    func request(_ item: ConfirmItem) throws -> ConfirmRequest {
        try ConfirmRequest.make(ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module,
                                                moduleName: "Vault", item: item), ref: ref)
    }

    func engine(_ pins: any ReceiverPinStore = InMemoryReceiverPinStore(),
                random: @escaping @Sendable () -> any RandomSource = { SystemRandomSource() }) -> ConfirmEngine {
        let t = now
        return ConfirmEngine(pins: pins, now: { t }, random: random)
    }

    /// A pin store that already trusts the vector's receiver.
    func pinned() throws -> InMemoryReceiverPinStore {
        let pins = InMemoryReceiverPinStore()
        let r = try #require(v.login.item.bundle?.receiver)
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: r.id, identity: r.identity, name: r.name,
                                  pinnedAt: now))
        return pins
    }

    /// Go's `VerifyAnswer` for an item with a mint, written out: the device's key, the v2 statement over the request
    /// hash, the envelope exactly on an approval with a receiver and sealed to its key, the bundle exactly on an
    /// approval.
    func verifies(_ a: ConfirmAnswerBody, _ item: ConfirmItem) throws -> Bool {
        let signPub = try v.signKey().publicKey.x963Representation
        guard a.deviceKey == ConfirmFormat.kid(signPub), let sig = a.sig.flatMap(ConfirmFormat.decode) else {
            return false
        }
        let approved = a.decision == .approved
        guard (a.envelope != nil) == (approved && item.mint?.receiver != nil), (a.bundle != nil) == approved else {
            return false
        }
        if let e = a.envelope {
            let key = try ConfirmFormat.decodeKey(try #require(item.mint?.receiver?.key))
            guard try ConfirmEnvelope.parse(e).kid == ConfirmFormat.kid(key) else { return false }
        }
        let statement = ConfirmCrypto.decisionStatement(
            request: ConfirmCrypto.requestHash(hub: v.hub, module: v.module, item), decision: a.decision,
            reason: a.reason, deviceKey: a.deviceKey ?? "", decidedAt: a.decidedAt, envelope: a.envelope, mint: true,
            bundle: a.bundle)
        return (try? ConfirmFormat.verify(key: signPub, message: statement, signature: sig)) != nil
    }

    func open(_ bundle: String, form: String = "add") throws -> DeviceBundle {
        let agree = try v.agreeKey()
        return try DeviceBundle.open(bundle, agree: agree.publicKey.x963Representation,
                                     bundleKey: try v.bundleKey().publicKey.x963Representation, hub: v.hub,
                                     module: v.module, account: v.bundle.acc, person: v.bundle.person, form: form,
                                     with: ConfirmVectorTests.opener(agree))
    }

    /// The bundle of an approval, opened as the phone opens it later.
    func saved(_ a: ConfirmAnswerBody) throws -> DeviceBundle {
        try open(try #require(a.bundle))
    }

    // MARK: Approval

    @Test func anApprovalMakesABundleThePhoneOpensAndAnEnvelopeTheReceiverOpens() async throws {
        let it = try item()
        let r = try request(it)
        let e = engine(try pinned())
        #expect(e.mintFacts(r) == MintFacts(
            given: [.init(key: "site", value: "https://example.com", isWebsite: true),
                    .init(key: "alias", value: "example.com"), .init(key: "login", value: "alice@example.com")],
            made: [.init(key: "password", length: 20)]))
        let approval = try e.approve(r, keys: try await keys(), trust: false, signBundle: try signBundle())
        let a = approval.answer
        #expect(approval.shown == nil)
        #expect(a.decision == .approved && a.reason.isEmpty && a.isSigned)
        #expect(try verifies(a, it))

        // The bundle: a form submission of the phone's own, sealed to its key, signed with its bundle key.
        let bundle = try #require(a.bundle)
        #expect(DeviceBundle.kid(of: bundle) == ConfirmFormat.kid(try v.agreeKey().publicKey.x963Representation))
        let saved = try open(bundle)
        #expect(saved.bound == ["site": "https://example.com", "alias": "example.com"])
        #expect(saved.values.keys.sorted() == ["login", "password"])
        #expect(saved.values["login"] == "alice@example.com")
        let password = try #require(saved.values["password"])
        #expect(password.utf8.count == 20)
        #expect(PasswordGenerator.holdsClasses(Array(password.utf8), symbol: false))
        #expect(Array(password.utf8).indices.filter { Array(password.utf8)[$0] == UInt8(ascii: "-") } == [6, 13])
        // Bound to its form: another form's binding does not open it.
        #expect(throws: ConfirmFormatError.signature) { try open(bundle, form: "edit") }

        // The envelope: the same values for the receiver, with the module's context.
        let envelope = try ConfirmEnvelope.open(try #require(a.envelope), with: try v.shortLivedKey(), hub: v.hub,
                                                module: v.module, receiver: "rcv_mac_1", confirm: it.id)
        #expect(envelope.values == saved.values && envelope.bound == saved.bound)
        #expect(envelope.context == it.mint?.context)
        #expect(envelope.request == ConfirmFormat.encode(r.requestHash))
        #expect(envelope.approvedAt == a.decidedAt)
        #expect(envelope.mint, "a mint's envelope is marked, and the mark is signed")

        // The v1 statement of the same answer does not verify: a mint is always v2.
        let v1 = ConfirmCrypto.decisionStatement(request: r.requestHash, decision: a.decision, reason: a.reason,
                                                 deviceKey: a.deviceKey ?? "", decidedAt: a.decidedAt,
                                                 envelope: a.envelope)
        #expect((try? ConfirmFormat.verify(key: try v.signKey().publicKey.x963Representation, message: v1,
                                           signature: try #require(ConfirmFormat.decode(a.sig ?? "")))) == nil)
        // Nothing prints the bundle.
        #expect(!a.description.contains(bundle) && a.description.contains("bundle: true"))
    }

    @Test func eachApprovalMakesANewPassword() async throws {
        let r = try request(try item())
        let e = engine(try pinned())
        var seen = Set<String>()
        for _ in 0..<5 {
            let a = try e.approve(r, keys: try await keys(), trust: false, signBundle: try signBundle()).answer
            seen.insert(try #require(try saved(a).values["password"]))
        }
        #expect(seen.count == 5)
    }

    @Test func theGeneratorTakesTheEnginesRandomSource() async throws {
        // A known stream: 0, 26, 52, 1, 27, 53, … gives "aA0bB1cC2dD3".
        var stream: [UInt8] = []
        for i in 0..<12 { stream += [UInt8(i % 26), UInt8(26 + i % 26), UInt8(52 + i % 10)] }
        let bytes = stream
        let it = try item { $0.generate = ["password": GenerateRule(length: 12, symbols: "none")] }
        let a = try engine(try pinned(), random: { StreamRandom(bytes) })
            .approve(try request(it), keys: try await keys(), trust: false, signBundle: try signBundle()).answer
        #expect(try saved(a).values["password"] == "aA0bB1cC2dD3")
    }

    @Test func theFloorHoldsWhateverTheItemAsks() async throws {
        let it = try item { $0.generate = ["password": GenerateRule(length: 8, symbols: "basic")] }
        let r = try request(it)
        #expect(engine().mintFacts(r)?.made == [.init(key: "password", length: 12)])
        let a = try engine(try pinned()).approve(r, keys: try await keys(), trust: false,
                                                 signBundle: try signBundle()).answer
        #expect(try saved(a).values["password"]?.utf8.count == 12)
        // A site capped at 10: the floor is the cap, so even an asked 8 gives 10.
        let capped = try request(try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "none", max: 10)] })
        #expect(engine().mintFacts(capped)?.made == [.init(key: "password", length: 10)])
        let short = try request(try item { $0.generate = ["password": GenerateRule(length: 8, symbols: "none", max: 10)] })
        #expect(engine().mintFacts(short)?.made == [.init(key: "password", length: 10)])
        let made = try engine(try pinned()).approve(short, keys: try await keys(), trust: false,
                                                    signBundle: try signBundle()).answer
        #expect(try saved(made).values["password"]?.utf8.count == 10)
    }

    @Test func twoGeneratedFieldsAndExtendedSymbols() async throws {
        let it = try item {
            $0.generate = ["password": GenerateRule(length: 24, symbols: "extended"),
                           "pin": GenerateRule(length: 8, symbols: "none", max: 8)]
        }
        let a = try engine(try pinned()).approve(try request(it), keys: try await keys(), trust: false,
                                                 signBundle: try signBundle()).answer
        let saved = try saved(a)
        #expect(saved.values["password"]?.utf8.count == 24)
        #expect(saved.values["pin"]?.utf8.count == 8)
        #expect(PasswordGenerator.holdsClasses(Array((saved.values["password"] ?? "").utf8), symbol: true))
    }

    @Test func aPatternFiltersAndOneNothingMeetsFailsSigned() async throws {
        let it = try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "basic", pattern: "[a-z]{3}.*")] }
        let a = try engine(try pinned()).approve(try request(it), keys: try await keys(), trust: false,
                                                 signBundle: try signBundle()).answer
        let password = try #require(try saved(a).values["password"])
        let lowercase = password.prefix(3).allSatisfy { $0.isLowercase }
        #expect(lowercase)

        // Passes the checks before Face ID, but no candidate matches: a signed failed/rules, nothing made or sent.
        let never = try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "basic", pattern: "x{20}")] }
        let r = try request(never)
        #expect(engine().mintFacts(r) != nil)
        let failed = try engine(try pinned()).approve(r, keys: try await keys(), trust: false,
                                                      signBundle: try signBundle()).answer
        #expect(failed.decision == .failed && failed.reason == "rules")
        #expect(failed.bundle == nil && failed.envelope == nil && failed.isSigned)
        #expect(try verifies(failed, never))
    }

    /// SR-A L3: a pattern that makes the regex engine backtrack for ages ends `failed`/`rules` within the budget, and so
    /// does any pattern check once the budget is spent; nothing is sealed.
    @Test func aPatternThatTakesTooLongEndsInRulesWithoutHanging() async throws {
        let slow = try item {
            $0.generate = ["password": GenerateRule(length: 64, symbols: "basic", pattern: "(([A-Za-z0-9-])+)+!")]
        }
        let start = ContinuousClock.now
        let a = try engine(try pinned()).approve(try request(slow), keys: try await keys(), trust: false,
                                                 signBundle: try signBundle()).answer
        #expect(ContinuousClock.now - start < .seconds(3))
        #expect(a.decision == .failed && a.reason == "rules" && a.bundle == nil && a.envelope == nil)

        let t = now
        let spent = ConfirmEngine(pins: try pinned(), now: { t }, patternBudget: .zero)
        let fine = try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "basic", pattern: ".*")] }
        let b = try spent.approve(try request(fine), keys: try await keys(), trust: false,
                                  signBundle: try signBundle()).answer
        #expect(b.decision == .failed && b.reason == "rules" && b.bundle == nil)
        // Without a pattern the budget does not matter.
        let none = try spent.approve(try request(try item()), keys: try await keys(), trust: false,
                                     signBundle: try signBundle()).answer
        #expect(none.decision == .approved)
    }

    @Test func aMintWithoutAReceiverReturnsOnlyTheBundle() async throws {
        let it = try item {
            $0.receiver = nil
            $0.context = ""
        }
        let r = try request(it)
        #expect(r.receiver == nil)
        #expect(engine().status(r) == .none)
        let a = try engine().approve(r, keys: try await keys(), trust: false, signBundle: try signBundle()).answer
        #expect(a.decision == .approved && a.envelope == nil && a.bundle != nil)
        #expect(try verifies(a, it))
    }

    // MARK: The receiver

    @Test func aNewReceiverIsTrustedFirstAndPinnedOnlyOnApproval() async throws {
        let pins = InMemoryReceiverPinStore()
        let it = try item()
        let r = try request(it)
        #expect(engine(pins).status(r) == .new(fingerprint: "YWKM KTLR HZN7 PWC2"))
        let denied = try engine(pins).approve(r, keys: try await keys(), trust: false, signBundle: try signBundle()).answer
        #expect(denied.decision == .denied && denied.reason == "untrusted" && denied.bundle == nil)
        #expect(try verifies(denied, it))
        #expect(try pins.pins(origin: origin).isEmpty)

        let a = try engine(pins).approve(r, keys: try await keys(), trust: true, signBundle: try signBundle()).answer
        #expect(a.decision == .approved && a.bundle != nil && a.envelope != nil)
        #expect(engine(pins).status(r) == .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: now))
    }

    @Test func aChangedOrBadReceiverKeyIsRefusedSigned() async throws {
        let pins = InMemoryReceiverPinStore()
        let r0 = try #require(v.login.item.bundle?.receiver)
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: r0.id,
                                  identity: ConfirmFormat.encode(P256.Signing.PrivateKey().publicKey.x963Representation),
                                  name: r0.name, pinnedAt: now))
        let it = try item()
        let changed = try engine(pins).approve(try request(it), keys: try await keys(), trust: true,
                                               signBundle: try signBundle()).answer
        #expect(changed.decision == .failed && changed.reason == "receiver_changed" && changed.bundle == nil)
        #expect(try verifies(changed, it))

        let other = try item { $0.receiver?.keyNonce = "lr_8" }
        let r = try request(other)
        #expect(engine().status(r) == .badKey)
        let bad = try engine().approve(r, keys: try await keys(), trust: true, signBundle: try signBundle()).answer
        #expect(bad.decision == .failed && bad.reason == "receiver_key" && bad.bundle == nil)
        #expect(try verifies(bad, other))
    }

    // MARK: Refusals

    @Test func whatBreaksTheMintRulesIsRefusedBeforeFaceID() async throws {
        let login = v.login.item
        var withBundle = try item()
        withBundle.bundle = login.bundle
        var withTrust = try item()
        withTrust.trust = ConfirmTrust(id: "rcv_x", name: "X", identity: try #require(login.bundle?.receiver?.identity))
        var anyone = try item()
        anyone.requires = ConfirmRequires.any
        let bad: [ConfirmItem] = [
            withBundle, withTrust, anyone,
            try item { $0.form = "Add" },
            try item { $0.generate = [:] },
            try item {
                $0.generate = ["a": GenerateRule(length: 20, symbols: "basic"), "b": GenerateRule(length: 20, symbols: "basic"),
                               "c": GenerateRule(length: 20, symbols: "basic")]
            },
            try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "basic", min: 40, max: 30)] },
            try item { $0.generate = ["password": GenerateRule(length: 20, symbols: "symbols")] },
            try item { $0.values["password"] = "given" ; $0.generate = ["password": GenerateRule(length: 20, symbols: "basic")] },
            try item { $0.bound["login"] = "alice@example.com" },
            try item { $0.values["login"] = "alice\u{0}@example.com" },
            try item { $0.values["login"] = "alice\u{2028}@example.com" },
            try item { $0.values["login"] = "alice\u{202e}@example.com" },
            try item { $0.values["login"] = "   " },
            try item { $0.values["login"] = String(repeating: "a", count: 513) },
            try item { $0.bound["site"] = "" },
            try item { $0.bound["alias"] = " " },
            try item { $0.values = Dictionary(uniqueKeysWithValues: (0..<9).map { ("k\($0)", "v") }) },
            try item { $0.context = "é" },
            try item {
                $0.receiver = nil
                $0.context = "{}"
            },
            try item { $0.receiver?.id = "" },
            try item { $0.receiver?.name = "" },
            try item {
                let identity = $0.receiver?.identity ?? ""
                $0.receiver?.key = identity
            },
            try item { $0.receiver?.keySig = "AAAA" },
        ]
        for (i, it) in bad.enumerated() {
            let r = try request(it)
            #expect(engine().mintFacts(r) == nil, "item \(i)")
            // After a Face ID the engine refuses it signed, and makes nothing.
            let a = try engine(try pinned()).approve(r, keys: try await keys(), trust: true,
                                                     signBundle: try signBundle()).answer
            #expect(a.decision == .failed && a.reason == "rules" && a.bundle == nil && a.envelope == nil, "item \(i)")
        }
        // The refusal before Face ID is unsigned.
        let unsigned = engine().unsigned(try request(bad[0]), .failed, reason: .rules)
        #expect(!unsigned.isSigned && unsigned.reason == "rules")
        // A zero-width joiner is clean text.
        #expect(engine().mintFacts(try request(try item { $0.values["login"] = "a\u{200d}b" })) != nil)
    }

    @Test func aMintNeedsTheBundleKey() async throws {
        let r = try request(try item())
        let k = try await keys()
        let e = engine(try pinned())
        #expect(throws: DeviceKeyError.unavailable) { _ = try e.approve(r, keys: k, trust: false) }
    }

    @Test func aMintIsNeitherAPairingNorAPlainConfirmation() throws {
        var it = try item()
        it.trust = ConfirmTrust(id: "rcv_x", name: "X", identity: try #require(v.login.item.bundle?.receiver?.identity))
        let r = try request(it)
        #expect(r.trust == nil && r.mint != nil)
        #expect(r.receiver?.id == "rcv_mac_1")
    }

    // MARK: The wire and the hash

    @Test func theItemDecodesAsTheHubSendsItAndItsHashCoversTheMint() throws {
        let json = """
        {"id":"vault:lr_x9","acc":"acc_abcdefgh234567ab","person":"per_bcdefgh234567abc","kind":"confirm",
         "title":"Create a login on example.com?","lines":["Through: macbook-pro"],"code":"4821","requires":"device",
         "created_at":"2027-01-15T08:00:00Z","expires_at":"2027-01-15T08:02:00Z","future":1,
         "mint":{"form":"add","values":{"login":"alice@example.com"},
                 "generate":{"password":{"length":20,"symbols":"basic","max":32,"pattern":null,"later":true}},
                 "bound":{"site":"https://example.com","alias":"example.com"},"also":"ignored"}}
        """
        let it = try HubJSON.decoder().decode(ConfirmItem.self, from: Data(json.utf8))
        let m = try #require(it.mint)
        #expect(m.form == "add" && m.values == ["login": "alice@example.com"] && m.receiver == nil && m.context == "")
        #expect(m.generate == ["password": GenerateRule(length: 20, symbols: "basic", max: 32)])
        let again = try HubJSON.decoder().decode(ConfirmItem.self, from: try HubJSON.encoder().encode(it))
        #expect(again == it)

        // The tuple: the plain item's fields, then the mint's.
        var plain = it
        plain.mint = nil
        let base = ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, plain)
        let mint = ConfirmFormat.tuple(["mint", "add", "1", "login", "alice@example.com", "1", "password", "20",
                                        "basic", "0", "32", "0", "", "2", "alias", "example.com", "site",
                                        "https://example.com", "", "0"])
        #expect(ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, it) == base + mint)
        // Every field of the mint changes the hash.
        let hash = ConfirmCrypto.requestHash(hub: v.hub, module: v.module, it)
        var changes: [ConfirmItem] = []
        for change: (inout ConfirmMint) -> Void in [
            { $0.form = "edit" }, { $0.values["login"] = "bella@example.com" }, { $0.generate["password"]?.length = 21 },
            { $0.generate["password"]?.symbols = "none" }, { $0.generate["password"]?.min = 1 },
            { $0.generate["password"]?.max = 33 }, { $0.generate["password"]?.maxConsecutive = 1 },
            { $0.generate["password"]?.pattern = ".*" }, { $0.bound["alias"] = "example.com-2" },
            { $0.context = "{}" },
        ] {
            var c = it
            change(&c.mint!)
            changes.append(c)
        }
        for c in changes { #expect(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, c) != hash) }
    }

    @Test func theAnswerCarriesTheBundleOnTheWire() throws {
        let body = ConfirmAnswerBody(cap: "c", device: "d", decision: .approved, decidedAt: 1, deviceKey: "k",
                                     envelope: "e", bundle: "dsealed.v2.x", sig: "s")
        let json = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(body)) as? [String: Any]
        #expect(json?["bundle"] as? String == "dsealed.v2.x")
        let none = ConfirmAnswerBody(cap: "c", device: "d", decision: .denied, decidedAt: 1)
        let plain = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(none)) as? [String: Any]
        #expect(plain?["bundle"] == nil)
        #expect(ConfirmReason(rawValue: "rules") == .rules)
        #expect(ConfirmMint.feature == "mint")
    }
}
