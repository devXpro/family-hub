import CryptoKit
import Foundation
@testable import HubKit
import Security
import Testing

/// The phone's steps on Go's vector: where the receiver stands, approvals for a receiver and to show, every signed
/// refusal, the unsigned denial, and the checks of a document against its push.
@Suite("Confirm: the phone's steps")
struct ConfirmEngineTests {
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

    func keys() async throws -> UnlockedDeviceKeys {
        let record = SoftwareDeviceKeyProvider.record(deviceID: ref.device, origin: origin, sign: try v.signKey(),
                                                      agree: try v.agreeKey(), bundle: try v.bundleKey(), now: now)
        return try await SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()).unlock(record, reason: "test")
    }

    func request(_ item: ConfirmItem) throws -> ConfirmRequest {
        try ConfirmRequest.make(ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module,
                                                moduleName: "Vault", item: item), ref: ref)
    }

    func engine(_ pins: any ReceiverPinStore = InMemoryReceiverPinStore(), at: Date? = nil) -> ConfirmEngine {
        let t = at ?? now
        return ConfirmEngine(pins: pins, now: { t })
    }

    func result(_ item: ConfirmItem, _ a: ConfirmAnswerBody) throws -> ConfirmVector.Result {
        ConfirmVector.Result(id: item.id, state: a.decision.rawValue, reason: a.reason.isEmpty ? nil : a.reason,
                             device: "iPhone", at: nil,
                             confirm: .init(via: "device", decidedAt: a.decidedAt, deviceKey: try #require(a.deviceKey),
                                            devicePub: try #require(v.keys["device_sign"]).public,
                                            request: ConfirmFormat.encode(ConfirmCrypto.requestHash(
                                                hub: v.hub, module: v.module, item)),
                                            sig: try #require(a.sig), envelope: a.envelope))
    }

    // MARK: The document

    @Test func aDocumentMustBeOpenAndTheHubsIdAndModuleThePushs() throws {
        let item = v.login.item
        #expect(throws: ConfirmCheckError.settled("denied")) {
            try ConfirmRequest.make(ConfirmDocument(state: "denied"), ref: ref)
        }
        for doc in [
            ConfirmDocument(state: "open", hub: "https://other.example.com", id: ref.id, module: v.module, item: item),
            ConfirmDocument(state: "open", hub: v.hub, id: "ntf_other", module: v.module, item: item),
            ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: "notes", item: item),
            ConfirmDocument(state: "open", hub: v.hub + "/", id: ref.id, module: v.module, item: item),
            ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module, item: nil),
        ] {
            #expect(throws: ConfirmCheckError.mismatch) { try ConfirmRequest.make(doc, ref: ref) }
        }
        let r = try request(item)
        #expect(ConfirmFormat.encode(r.requestHash) == v.login.requestHash)
        #expect(r.moduleName == "Vault")
        #expect(r.expected.map(\.key) == ["site"])
        #expect(r.showSeconds == nil)
        #expect(try request(v.show.item).showSeconds == 30)
    }

    // MARK: Receivers

    @Test func aReceiverIsNewThenPinnedAndAnotherKeyForItIsAChange() async throws {
        let pins = InMemoryReceiverPinStore()
        let r = try request(v.login.item)
        #expect(engine(pins).status(r) == .new(fingerprint: "YWKM KTLR HZN7 PWC2"))
        let approval = try engine(pins).approve(r, keys: try await keys(), trust: true)
        #expect(approval.answer.decision == .approved)
        #expect(engine(pins).status(r) == .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: now))

        let stranger = P256.Signing.PrivateKey().publicKey.x963Representation
        try pins.delete(origin: origin, module: v.module, receiver: "rcv_mac_1")
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_mac_1",
                                  identity: ConfirmFormat.encode(stranger), name: "Mac", pinnedAt: now))
        #expect(engine(pins).status(r) == .changed(pinned: ConfirmFormat.fingerprint(stranger),
                                                   offered: "YWKM KTLR HZN7 PWC2"))
        let refused = try engine(pins).approve(r, keys: try await keys(), trust: true)
        #expect(refused.answer.decision == .failed && refused.answer.reason == "receiver_changed")
        #expect(refused.answer.envelope == nil && refused.answer.isSigned)
        #expect(ConfirmVector.verifies(try result(v.login.item, refused.answer), item: v.login.item, hub: v.hub,
                                       module: v.module))
        // The pin is not replaced by the refused key.
        #expect(try pins.pin(origin: origin, module: v.module, receiver: "rcv_mac_1")?.identity
                == ConfirmFormat.encode(stranger))
    }

    @Test func aNewReceiverThePersonDidNotTrustIsDeniedUntrusted() async throws {
        let pins = InMemoryReceiverPinStore()
        let r = try request(v.login.item)
        let answer = try engine(pins).approve(r, keys: try await keys(), trust: false).answer
        #expect(answer.decision == .denied && answer.reason == "untrusted" && answer.envelope == nil)
        #expect(try pins.pins(origin: origin).isEmpty)
    }

    @Test func anExpiredOrTooLongLivedReceiverKeyIsRefused() async throws {
        let r = try request(v.login.item)
        let exp = try #require(v.login.item.bundle?.receiver?.keyExp)
        for at in [Date(timeIntervalSince1970: TimeInterval(exp)), Date(timeIntervalSince1970: TimeInterval(exp - 3601))] {
            let e = engine(at: at)
            #expect(e.status(r) == .badKey)
            let answer = try e.approve(r, keys: try await keys(), trust: true).answer
            #expect(answer.decision == .failed && answer.reason == "receiver_key")
        }
        // Another module's statement does not verify.
        var item = v.login.item
        item.bundle?.receiver?.keyNonce = "lr_8"
        #expect(engine().status(try request(item)) == .badKey)
    }

    @Test func aPinIsAddedNeverReplaced() throws {
        let pins = InMemoryReceiverPinStore()
        let pin = ReceiverPin(origin: origin, module: v.module, receiver: "rcv_mac_1", identity: "a", name: "Mac",
                              pinnedAt: now)
        try pins.save(pin)
        #expect(throws: KeychainError(status: errSecDuplicateItem)) {
            try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_mac_1", identity: "b",
                                      name: "Mac", pinnedAt: now))
        }
        #expect(try pins.pin(origin: origin, module: v.module, receiver: "rcv_mac_1")?.identity == "a")
    }

    @Test func aPinThatCannotBeReadIsNeverTakenForNew() async throws {
        let pins = BrokenPins()
        pins.failRead = true
        let r = try request(v.login.item)
        #expect(engine(pins).status(r) == .unknown)
        let k = try await keys()
        #expect(throws: KeychainError.self) { try engine(pins).approve(r, keys: k, trust: true) }
        #expect(throws: KeychainError.self) { try engine(pins).trusted(r) }
        pins.failRead = false
        #expect(try pins.pins(origin: origin).isEmpty)
    }

    @Test func aNewReceiverIsPinnedOnlyOnceItsBundleHoldsTheExpectedValues() async throws {
        let pins = InMemoryReceiverPinStore()
        var item = v.login.item
        item.bundle?.expect = try #require(v.expectRefusals.first)
        let answer = try engine(pins).approve(try request(item), keys: try await keys(), trust: true).answer
        #expect(answer.decision == .failed && answer.reason == "mismatch")
        #expect(try pins.pins(origin: origin).isEmpty)
    }

    @Test func aPinThatCannotBeSavedSendsNothing() async throws {
        let pins = BrokenPins()
        pins.failSave = true
        let r = try request(v.login.item)
        let k = try await keys()
        #expect(throws: KeychainError.self) { try engine(pins).approve(r, keys: k, trust: true) }
        pins.failSave = false
        #expect(try pins.pins(origin: origin).isEmpty)
    }

    @Test func aSignatureThatFailsIsPassingNotKeysGone() async throws {
        let good = try await keys()
        let failing = UnlockedDeviceKeys(signPublic: good.signPublic, agreePublic: good.agreePublic,
                                         bundlePublic: good.bundlePublic,
                                         sign: { _ in throw DeviceKeyError.failed },
                                         open: { try good.open($0, info: $1) })
        let pins = InMemoryReceiverPinStore()
        #expect(throws: DeviceKeyError.failed) {
            try engine(pins).approve(try request(v.login.item), keys: failing, trust: true)
        }
        #expect(try pins.pins(origin: origin).isEmpty, "nothing was sent, so nothing was trusted")
        var plain = v.login.item
        plain.bundle = nil
        #expect(throws: DeviceKeyError.failed) { try engine().approve(try request(plain), keys: failing, trust: false) }
    }

    @Test func theTrustStepListsTheModulesOtherTrustedReceivers() throws {
        let pins = InMemoryReceiverPinStore()
        let r = try request(v.login.item)
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_b", identity: "x", name: "Bella's Mac",
                                  pinnedAt: now))
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_a", identity: "y", name: "Alice's Mac",
                                  pinnedAt: now))
        try pins.save(ReceiverPin(origin: origin, module: "notes", receiver: "rcv_c", identity: "z", name: "Other",
                                  pinnedAt: now))
        let other = try #require(HubOrigin("https://other.example.com"))
        try pins.save(ReceiverPin(origin: other, module: v.module, receiver: "rcv_d", identity: "w", name: "Elsewhere",
                                  pinnedAt: now))
        #expect(try engine(pins).trusted(r).map(\.receiver) == ["rcv_a", "rcv_b"])
        // The request's own receiver, once pinned, is not "another".
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_mac_1", identity: "v", name: "Mac",
                                  pinnedAt: now))
        #expect(try engine(pins).trusted(r).map(\.receiver) == ["rcv_a", "rcv_b"])
    }

    @Test func onlyAnotherHashOfTheEnrolledFacesSaysTheKeysAreGone() async throws {
        var record = SoftwareDeviceKeyProvider.record(deviceID: ref.device, origin: origin, sign: try v.signKey(),
                                                      agree: try v.agreeKey(), bundle: try v.bundleKey(),
                                                      now: now)
        #expect(!record.facesChanged(Data([1])), "no hash saved: unknown is not a change")
        record.biometry = Data([1])
        #expect(!record.facesChanged(Data([1])) && !record.facesChanged(nil))
        #expect(record.facesChanged(Data([2])))
        let decoded = try JSONDecoder().decode(DeviceKeyRecord.self, from: try JSONEncoder().encode(record))
        #expect(decoded.biometry == Data([1]))
    }

    // MARK: Approvals

    @Test func anApprovalForAReceiverSealsTheValuesToItAndSigns() async throws {
        let r = try request(v.login.item)
        let answer = try engine().approve(r, keys: try await keys(), trust: true).answer
        #expect(answer.decision == .approved && answer.cap == ref.cap && answer.device == ref.device)
        #expect(answer.deviceKey == v.keys["device_sign"]?.kid)
        #expect(ConfirmVector.verifies(try result(v.login.item, answer), item: v.login.item, hub: v.hub,
                                       module: v.module))
        let e = try ConfirmEnvelope.open(try #require(answer.envelope), with: try v.shortLivedKey(), hub: v.hub,
                                         module: v.module, receiver: "rcv_mac_1", confirm: v.login.item.id)
        #expect(e.values == v.bundle.plain.values && e.bound == v.bundle.plain.bound)
        #expect(e.context == v.login.item.bundle?.context && e.approvedAt == answer.decidedAt)
        #expect(e.request == v.login.requestHash)
        // The envelope was not sealed for another receiver or confirmation.
        #expect(throws: ConfirmFormatError.open) {
            try ConfirmEnvelope.open(try #require(answer.envelope), with: try v.shortLivedKey(), hub: v.hub,
                                     module: v.module, receiver: "rcv_mac_2", confirm: v.login.item.id)
        }
    }

    @Test func anApprovalToShowHandsTheValuesBackAndSealsNothing() async throws {
        let approval = try engine().approve(try request(v.show.item), keys: try await keys(), trust: false)
        #expect(approval.answer.decision == .approved && approval.answer.envelope == nil)
        #expect(approval.shown == v.bundle.plain)
        #expect(ConfirmVector.verifies(try result(v.show.item, approval.answer), item: v.show.item, hub: v.hub,
                                       module: v.module))
    }

    @Test func aPlainConfirmationIsApprovedSignedWithNothingOpened() async throws {
        var item = v.login.item
        item.bundle = nil
        let approval = try engine().approve(try request(item), keys: try await keys(), trust: false)
        #expect(approval.answer.decision == .approved && approval.answer.envelope == nil && approval.shown == nil)
        #expect(ConfirmVector.verifies(try result(item, approval.answer), item: item, hub: v.hub, module: v.module))
    }

    @Test func anExpectTheBundleDoesNotHoldIsASignedMismatch() async throws {
        for e in v.expectRefusals {
            var item = v.login.item
            item.bundle?.expect = e
            let answer = try engine().approve(try request(item), keys: try await keys(), trust: true).answer
            #expect(answer.decision == .failed && answer.reason == "mismatch" && answer.envelope == nil, "\(e)")
            #expect(ConfirmVector.verifies(try result(item, answer), item: item, hub: v.hub, module: v.module))
        }
    }

    @Test func aBundleOfAnotherPersonAccountOrFormDoesNotOpen() async throws {
        for change in [{ (i: inout ConfirmItem) in i.person = "per_cccccccccccccccc" },
                       { (i: inout ConfirmItem) in i.account = "acc_bbbbbbbbbbbbbbbb" },
                       { (i: inout ConfirmItem) in i.bundle?.form = "edit" }] {
            var item = v.login.item
            change(&item)
            let answer = try engine().approve(try request(item), keys: try await keys(), trust: true).answer
            #expect(answer.decision == .failed && answer.reason == "open")
        }
    }

    /// SR1's M1: a bundle sealed to this phone's public agree key by someone else (a lying hub), unsigned or signed
    /// by another key. The phone tells it apart before Face ID (`bundleSigned`), and even after it refuses it with a
    /// signed failed/open before anything else: no receiver is pinned, nothing opens, no envelope.
    @Test func aBundleThisPhoneDidNotSignIsRefusedBeforeAnything() async throws {
        let bundleKey = try v.bundleKey().publicKey.x963Representation
        #expect(engine().bundleSigned(try request(v.login.item), by: bundleKey))
        #expect(!engine().bundleSigned(try request(v.login.item), by: try v.signKey().publicKey.x963Representation))
        var plain = v.login.item
        plain.bundle = nil
        #expect(engine().bundleSigned(try request(plain), by: bundleKey), "nothing to check without a bundle")
        #expect(v.forgedBundles.count == 6)
        for f in v.forgedBundles {
            for base in [v.login.item, v.show.item] {
                var item = base
                item.bundle?.value = f.value
                let r = try request(item)
                #expect(!engine().bundleSigned(r, by: bundleKey), "\(f.name)")
                let pins = InMemoryReceiverPinStore()
                let approval = try engine(pins).approve(r, keys: try await keys(), trust: true)
                #expect(approval.answer.decision == .failed && approval.answer.reason == "open", "\(f.name)")
                #expect(approval.answer.envelope == nil && approval.shown == nil && approval.answer.isSigned)
                #expect(try pins.pins(origin: origin).isEmpty, "no receiver trusted for a forged bundle")
                #expect(ConfirmVector.verifies(try result(item, approval.answer), item: item, hub: v.hub,
                                               module: v.module))
            }
        }
    }

    @Test func aDenialIsUnsignedAndCarriesNoKey() throws {
        let answer = engine().unsigned(try request(v.login.item), .denied)
        #expect(answer.decision == .denied && !answer.isSigned && answer.envelope == nil && answer.reason == "")
        #expect(answer.decidedAt == Int64(v.now + 42) * 1000)
        #expect(!answer.description.contains(ref.cap))
        let json = String(decoding: try HubJSON.encoder().encode(answer), as: UTF8.self)
        #expect(json.contains("\"decision\":\"denied\"") && !json.contains("sig"))
    }

    // MARK: Keys

    @Test func theKeyringMakesProvenKeysAndSealsFormFieldsToThemOnly() async throws {
        let store = InMemoryDeviceKeyStore()
        let keyring = DeviceKeyring(store: store, provider: SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()))
        let entry = try #require(PushDeviceEntry(deviceID: ref.device, origin: origin, personID: "per_bcdefgh234567abc",
                                                 platform: .ios, sealKey: Data(count: 32)))
        #expect(keyring.record(for: entry) == nil)
        let record = try await keyring.enable(entry, hub: v.hub, reason: "Turn on confirmations")
        let wire = try #require(record.wire)
        #expect(FakeHub.checkKeys(wire, hub: v.hub, device: entry.deviceID) != nil)
        #expect(keyring.record(for: entry) == record)
        #expect(!record.description.contains(ConfirmFormat.encode(record.signBlob)))

        #expect(try keyring.sealBundle(values: ["password": ""], bound: ["site": "x"], entry: entry, hub: v.hub,
                                       module: v.module, account: "acc_a", person: "per_b", form: "add") == nil)
        let value = try #require(try keyring.sealBundle(values: ["password": "p", "pin": ""], bound: ["site": "s", "note": ""],
                                                        entry: entry, hub: v.hub, module: v.module, account: "acc_a",
                                                        person: "per_b", form: "add"))
        #expect(DeviceBundle.kid(of: value) == record.agreeKID)
        let keys = try await keyring.unlock(record, reason: "test")
        let opened = try DeviceBundle.open(value, agree: keys.agreePublic, bundleKey: record.bundlePublic,
                                           hub: v.hub, module: v.module, account: "acc_a", person: "per_b",
                                           form: "add", with: { try keys.open($0, info: $1) })
        #expect(opened.values == ["password": "p"] && opened.bound == ["site": "s"])
        // Signed with the record's bundle key, which no registration carries; an unsigned copy is no bundle.
        #expect(keys.bundlePublic == record.bundlePublic)
        try DeviceBundle.verify(value, bundleKey: record.bundlePublic, hub: v.hub, module: v.module,
                                account: "acc_a", person: "per_b", form: "add")
        let registered = String(decoding: try HubJSON.encoder().encode(wire), as: UTF8.self)
        #expect(!registered.contains(ConfirmFormat.encode(record.bundlePublic)), "the bundle key is never registered")
        #expect(!record.description.contains(ConfirmFormat.encode(record.bundleBlob)))
        let lastDot = try #require(value.lastIndex(of: "."))
        let unsigned = String(value[..<lastDot])
        #expect(DeviceBundle.kid(of: unsigned) == nil)

        // A record of another kind is never used, and keys are forgotten on request.
        let se = DeviceKeyring(store: store, provider: SecureEnclaveKeyProvider())
        #expect(se.record(for: entry) == nil)
        keyring.forget(deviceID: entry.deviceID)
        #expect(keyring.record(for: entry) == nil)
    }

    @Test func aCancelledFaceIDMakesNoKeys() async throws {
        struct Cancelling: UserVerifier {
            func verifyUser(reason: String) async throws(PasskeyError) { throw .cancelled }
        }
        let store = InMemoryDeviceKeyStore()
        let keyring = DeviceKeyring(store: store, provider: SoftwareDeviceKeyProvider(verifier: Cancelling()))
        let entry = try #require(PushDeviceEntry(deviceID: ref.device, origin: origin, personID: "per_b",
                                                 platform: .ios, sealKey: Data(count: 32)))
        await #expect(throws: DeviceKeyError.cancelled) { try await keyring.enable(entry, hub: v.hub, reason: "x") }
        #expect(try store.record(deviceID: entry.deviceID) == nil)
    }

    @Test func theFormatsRefuseWhatGoRefuses() {
        #expect(ConfirmFormat.decode("AA==") == nil, "no padding")
        #expect(ConfirmFormat.decode("AB") == nil, "no stray bits")
        #expect(ConfirmFormat.decode("A+") == nil, "base64url only")
        #expect(ConfirmFormat.decode("AA") == Data([0]))
        #expect(throws: ConfirmFormatError.key) { try ConfirmFormat.decodeKey(ConfirmFormat.encode(Data(count: 65))) }
        #expect(throws: ConfirmFormatError.format) { try DeviceBundle.parse("dsealed.v2.short.AAAA.AAAA") }
        #expect(throws: ConfirmFormatError.format) {
            try DeviceBundle.parse("dsealed.v2." + String(repeating: "A", count: 22) + "." + String(repeating: "A", count: 4000)
                                   + "." + String(repeating: "A", count: 86))
        }
        #expect(DeviceBundle.isKey("password") && !DeviceBundle.isKey("Password") && !DeviceBundle.isKey("_x"))
    }
}

/// Pins whose reads or saves fail on demand (a locked phone's Keychain).
final class BrokenPins: ReceiverPinStore, @unchecked Sendable {
    var failRead = false
    var failSave = false
    let inner = InMemoryReceiverPinStore()

    func pin(origin: HubOrigin, module: String, receiver: String) throws -> ReceiverPin? {
        if failRead { throw KeychainError(status: errSecInteractionNotAllowed) }
        return try inner.pin(origin: origin, module: module, receiver: receiver)
    }

    func pins(origin: HubOrigin) throws -> [ReceiverPin] {
        if failRead { throw KeychainError(status: errSecInteractionNotAllowed) }
        return try inner.pins(origin: origin)
    }

    func save(_ pin: ReceiverPin) throws {
        if failSave { throw KeychainError(status: errSecInteractionNotAllowed) }
        try inner.save(pin)
    }

    func delete(origin: HubOrigin, module: String, receiver: String) throws {
        try inner.delete(origin: origin, module: module, receiver: receiver)
    }
}
