import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// The export of sealed logins (docs/CONTRACT.md "Tabs", the action kind `export`): the wire shapes, the checks before
/// Face ID, the batch opener's one Face ID, and what the other app gets of an opened bundle.
@Suite("Export: logins to another app")
struct ExportTests {
    static let origin = HubOrigin("https://hub.example.org")!
    static let binding = SealedPrefill.Binding(hub: origin.string, module: "vault", account: "acc_1", person: "per_1")
    static let mapping = ExportMapping(forms: ["add", "edit"], url: "site", username: "login", password: "password")

    final class Counting: UserVerifier, @unchecked Sendable {
        private let lock = NSLock()
        private var asked = 0
        var cancels = false
        var count: Int { lock.withLock { asked } }
        func verifyUser(reason: String) async throws(PasskeyError) {
            lock.withLock { asked += 1 }
            if cancels { throw .cancelled }
        }
    }

    struct Phone {
        let keyring: DeviceKeyring
        let record: DeviceKeyRecord
        let entry: PushDeviceEntry
        let verifier: Counting
    }

    static func phone() -> Phone {
        let verifier = Counting()
        let store = InMemoryDeviceKeyStore()
        let provider = SoftwareDeviceKeyProvider(verifier: verifier)
        let entry = PushDeviceEntry.make(origin: origin, personID: "per_1", platform: .ios)
        var record = (try? provider.make(deviceID: entry.deviceID, origin: origin, now: Date()))!
        record.proof = Data("p".utf8)
        try? store.save(record)
        return Phone(keyring: DeviceKeyring(store: store, provider: provider), record: record, entry: entry,
                     verifier: verifier)
    }

    static func seal(_ phone: Phone, values: [String: String] = ["password": "hunter2", "login": "alice@example.com"],
                     bound: [String: String] = ["site": "https://a.example", "alias": "a.example"],
                     form: String = "add", person: String = "per_1") throws -> String {
        try #require(try phone.keyring.sealBundle(values: values, bound: bound, entry: phone.entry,
                                                  hub: origin.string, module: "vault", account: "acc_1",
                                                  person: person, form: form))
    }

    static func item(_ id: String, _ value: String, form: String = "add",
                     expect: [String: String] = ["alias": "a.example"]) -> TabExportItem {
        TabExportItem(id: id, title: "a.example", note: "From the vault", bundle: FormBundle(form: form, value: value),
                      expect: expect)
    }

    // MARK: Wire

    @Test func theListAndTheBundlesDecode() throws {
        let list = try JSONDecoder().decode(TabExportList.self, from: Data("""
            {"export":{"kind":"password","forms":["add"],"url":"site","username":"login","password":"password",
             "extra":1},"items":[{"id":"r1","title":"a.example","subtitle":"a.example"},{"id":"r2","title":"b",
             "subtitle":""}]}
            """.utf8))
        #expect(list.export == ExportMapping(forms: ["add"], url: "site", username: "login", password: "password"))
        #expect(list.items.map(\.id) == ["r1", "r2"] && list.items[1].subtitle == nil)
        let bundles = try JSONDecoder().decode(TabExportBundles.self, from: Data("""
            {"export":{"kind":"password","forms":["add"],"url":"site","password":"password"},
             "items":[{"id":"r1","title":"a","note":"n","bundle":{"form":"add","value":"dsealed.v2.x"},
                       "expect":{"alias":"a"}}],"dropped":2}
            """.utf8))
        #expect(bundles.export.username == nil && bundles.dropped == 2)
        #expect(bundles.items == [TabExportItem(id: "r1", title: "a", note: "n",
                                                bundle: FormBundle(form: "add", value: "dsealed.v2.x"),
                                                expect: ["alias": "a"])])
        let bare = try JSONDecoder().decode(TabExportBundles.self, from: Data("""
            {"export":{"kind":"password","forms":["add"],"url":"site","password":"password"}}
            """.utf8))
        #expect(bare.items.isEmpty && bare.dropped == 0)
    }

    @Test func anItemNeverPrintsItsBundle() {
        let item = Self.item("r1", "dsealed.v2.SECRET")
        #expect(!item.description.contains("SECRET"))
        let credential = ExportCredential(title: "t", username: "alice", password: "hunter2",
                                          urls: [URL(string: "https://a.example")!])
        #expect(!credential.description.contains("hunter2") && !credential.description.contains("alice"))
    }

    @Test func theRequestOmitsIDsForTheList() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        let list = TabExportRequest(.document("export"), export: "login")
        #expect(String(decoding: try encoder.encode(list), as: UTF8.self)
            == #"{"action":"export","export":"login","row":"","section":""}"#)
        let one = TabExportRequest(TabActionRequest(section: "logins", row: "r1", action: "export"), export: "login",
                                   ids: ["r1"])
        #expect(String(decoding: try encoder.encode(one), as: UTF8.self)
            == #"{"action":"export","export":"login","ids":["r1"],"row":"r1","section":"logins"}"#)
    }

    @Test func anExportActionIsAKindTheAppRuns() throws {
        let action = try JSONDecoder().decode(TabAction.self, from: Data(
            #"{"id":"export","title":"Move","icon":"share","export":"login"}"#.utf8))
        #expect(action.kind == .export("login"))
        #expect(try JSONDecoder().decode(TabAction.self, from: Data(
            #"{"id":"x","title":"X","export":"Not-A-Key"}"#.utf8)).kind == nil)
        // A form wins, as for the other kinds.
        #expect(TabAction(id: "x", title: "X", form: "add", export: "login").kind == nil)
        let back = try JSONDecoder().decode(TabAction.self, from: JSONEncoder().encode(action))
        #expect(back == action)
    }

    @Test func theClientPostsTheExportRoute() async throws {
        let (c, log) = try PushTabsClientTests().client { _, body in
            let ids = String(decoding: body, as: UTF8.self).contains("\"ids\"")
            return .answer(.json(200, ids
                ? #"{"export":{"kind":"password","forms":["add"],"url":"site","password":"password"},"items":[],"dropped":1}"#
                : #"{"export":{"kind":"password","forms":["add"],"url":"site","password":"password"},"items":[{"id":"r1","title":"a"}]}"#))
        }
        var request = TabExportRequest(.document("export"), export: "login", ids: ["stray"])
        let list = try await c.tabExportList(moduleID: "vault", language: "pl", request)
        #expect(list.items.map(\.id) == ["r1"])
        let (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "POST", "/api/account/modules/vault/tab/export", write: true)
        #expect(r.url?.query == "lang=pl")
        #expect(!String(decoding: body, as: UTF8.self).contains("ids"), "a list call never sends ids")
        request.ids = ["r1"]
        let bundles = try await c.tabExportBundles(moduleID: "vault", language: "pl", request)
        #expect(bundles.dropped == 1)
    }

    @Test func aRefusalIsAnActionRefusal() async throws {
        let (c, _) = try PushTabsClientTests().client { _, _ in
            .answer(.json(422, #"{"error":"action_refused","message":"Not here."}"#))
        }
        let err = await #expect(throws: HubError.self) {
            _ = try await c.tabExportList(moduleID: "vault", language: "en",
                                          TabExportRequest(.document("export"), export: "login"))
        }
        #expect(err?.code == .actionRefused && err?.refusal == "Not here.")
    }

    // MARK: Preflight

    @Test func aBundleThisPhoneSealedPasses() throws {
        let phone = Self.phone()
        let item = Self.item("r1", try Self.seal(phone))
        #expect(ExportPreflight.check(item, export: Self.mapping, own: phone.record.agreeKID, others: [],
                                      bundleKey: phone.record.bundlePublic, binding: Self.binding) == nil)
    }

    @Test func anotherPhonesBundleIsNamedAndAnUnknownOneIsNot() throws {
        let mine = Self.phone()
        let other = Self.phone()
        let item = Self.item("r1", try Self.seal(other))
        let print = other.record.agreeFingerprint
        #expect(ConfirmFormat.fingerprint(kid: other.record.agreeKID) == print)
        #expect(ExportPreflight.check(item, export: Self.mapping, own: mine.record.agreeKID, others: [print],
                                      bundleKey: mine.record.bundlePublic, binding: Self.binding) == .otherPhone)
        #expect(ExportPreflight.check(item, export: Self.mapping, own: mine.record.agreeKID, others: [],
                                      bundleKey: mine.record.bundlePublic, binding: Self.binding) == .notHere)
    }

    @Test func anAndroidPhonesBundleIsNamedAsAnotherDevice() throws {
        let mine = Self.phone()
        let other = Self.phone()
        let item = Self.item("r1", try Self.seal(other))
        let print = other.record.agreeFingerprint
        #expect(ExportPreflight.check(item, export: Self.mapping, own: mine.record.agreeKID, others: [],
                                      otherDevices: [print], bundleKey: mine.record.bundlePublic,
                                      binding: Self.binding) == .otherDevice)
        let (open, skipped) = ExportPreflight.split([item], export: Self.mapping, own: mine.record.agreeKID,
                                                    others: [], otherDevices: [print],
                                                    bundleKey: mine.record.bundlePublic, binding: Self.binding)
        #expect(open.isEmpty && skipped.map(\.reason) == [.otherDevice])
    }

    @Test func aBundleSignedByAnotherKeyIsNotMadeHere() throws {
        let phone = Self.phone()
        // Sealed to this phone's own agree key, but signed with a key that is not its bundle key.
        let forger = P256.Signing.PrivateKey()
        let value = try DeviceBundle(values: ["password": "x"], bound: ["site": "https://a.example"])
            .seal(to: phone.record.agreePublic, hub: Self.origin.string, module: "vault", account: "acc_1",
                  person: "per_1", form: "add", sign: { try forger.signature(for: $0).rawRepresentation })
        #expect(ExportPreflight.check(Self.item("r1", value), export: Self.mapping, own: phone.record.agreeKID,
                                      others: [], bundleKey: phone.record.bundlePublic, binding: Self.binding)
            == .notMade)
    }

    @Test func aBundleOfAnotherBindingIsNotMadeHere() throws {
        let phone = Self.phone()
        // Another person's bundle of this phone: the signature binds the person.
        let value = try Self.seal(phone, person: "per_2")
        #expect(ExportPreflight.check(Self.item("r1", value), export: Self.mapping, own: phone.record.agreeKID,
                                      others: [], bundleKey: phone.record.bundlePublic, binding: Self.binding)
            == .notMade)
    }

    @Test func aBadFormIsNotMadeHere() throws {
        let phone = Self.phone()
        let value = try Self.seal(phone, form: "notes")
        let check = { (item: TabExportItem, export: ExportMapping) in
            ExportPreflight.check(item, export: export, own: phone.record.agreeKID, others: [],
                                  bundleKey: phone.record.bundlePublic, binding: Self.binding)
        }
        // A form the export does not take.
        #expect(check(Self.item("r1", value, form: "notes"), Self.mapping) == .notMade)
        // A form the export takes, but the bundle is another form's (the signature binds the form).
        #expect(check(Self.item("r1", value, form: "add"), Self.mapping) == .notMade)
        // Not a key, not a bundle, an export of a kind the app does not know.
        #expect(check(Self.item("r1", value, form: "Add"), Self.mapping) == .notMade)
        #expect(check(Self.item("r1", "dsealed.v2.nope", form: "add"), Self.mapping) == .notMade)
        let good = Self.item("r1", try Self.seal(phone))
        var other = Self.mapping
        other.kind = "card"
        #expect(check(good, other) == .notMade)
    }

    @Test func theSameBundleTwiceOpensOnce() throws {
        let phone = Self.phone()
        let value = try Self.seal(phone)
        let (open, skipped) = ExportPreflight.split([Self.item("r1", value), Self.item("r2", value)],
                                                    export: Self.mapping, own: phone.record.agreeKID, others: [],
                                                    bundleKey: phone.record.bundlePublic, binding: Self.binding)
        #expect(open.map(\.id) == ["r1"])
        #expect(skipped.map(\.item.id) == ["r2"] && skipped.map(\.reason) == [.notMade])
    }

    @Test func aMappingThatNamesOneFieldTwiceIsNotUsable() throws {
        let phone = Self.phone()
        let item = Self.item("r1", try Self.seal(phone))
        let check = { (export: ExportMapping) in
            ExportPreflight.check(item, export: export, own: phone.record.agreeKID, others: [],
                                  bundleKey: phone.record.bundlePublic, binding: Self.binding)
        }
        #expect(Self.mapping.isUsable)
        for (url, username, password) in [("site", "password", "password"), ("password", "login", "password"),
                                          ("site", "site", "password"), ("site", "login", "login")] {
            let export = ExportMapping(forms: ["add"], url: url, username: username, password: password)
            #expect(!export.isUsable)
            #expect(check(export) == .notMade)
        }
        #expect(ExportMapping(forms: ["add"], url: "password", password: "password").isUsable == false)
        #expect(ExportMapping(forms: ["add"], url: "site", password: "password").isUsable)
    }

    @Test func onlyTheAskedIDsAreKeptAndAnIDTwiceRefusesTheAnswer() {
        let items = [Self.item("r1", "v1"), Self.item("r9", "v9"), Self.item("r2", "v2")]
        let kept = ExportPreflight.asked(items, ids: ["r1", "r2"])
        #expect(kept?.items.map(\.id) == ["r1", "r2"] && kept?.extra == 1)
        // A lying hub answers one ticked id with several bundles: nothing of it is opened.
        #expect(ExportPreflight.asked(items + [Self.item("r1", "v3")], ids: ["r1", "r2"]) == nil)
        // A repeated id that was not asked is only left out.
        let other = ExportPreflight.asked(items + [Self.item("r9", "v8")], ids: ["r1"])
        #expect(other?.items.map(\.id) == ["r1"] && other?.extra == 3)
    }

    // MARK: The batch opener

    private func openAll(_ phone: Phone, _ values: [String]) async throws -> [Result<DeviceBundle, any Error>] {
        try await phone.keyring.openBundles(values.map { ($0, "add") }, record: phone.record, hub: Self.origin.string,
                                            module: "vault", account: "acc_1", person: "per_1", reason: "Move")
    }

    @Test func oneVerificationOpensEveryListedBundle() async throws {
        let phone = Self.phone()
        let a = try Self.seal(phone, values: ["password": "one"])
        let b = try Self.seal(phone, values: ["password": "two"])
        let results = try await openAll(phone, [a, b])
        #expect(try results.map { try $0.get().values["password"] } == ["one", "two"])
        #expect(phone.verifier.count == 1)
    }

    @Test func aStringNotInTheListIsRefusedAndEndsIt() async throws {
        let phone = Self.phone()
        let a = try Self.seal(phone)
        let b = try Self.seal(phone)
        let opener = try await phone.keyring.provider.unlockBatchOpener(phone.record, reason: "Move", bundles: [a])
        #expect(throws: DeviceKeyError.invalidated) { _ = try opener.open(b, info: Data()) }
        #expect(opener.isInvalidated, "the first error ends it")
        #expect(throws: DeviceKeyError.invalidated) { _ = try opener.open(a, info: Data()) }
    }

    @Test func eachStringOpensOnceAndTheLastEndsIt() async throws {
        let phone = Self.phone()
        let a = try Self.seal(phone)
        let b = try Self.seal(phone)
        let opener = try await phone.keyring.provider.unlockBatchOpener(phone.record, reason: "Move", bundles: [a, b])
        let open = { (value: String) throws -> DeviceBundle in
            try DeviceBundle.open(value, agree: phone.record.agreePublic, bundleKey: phone.record.bundlePublic,
                                  hub: Self.origin.string, module: "vault", account: "acc_1", person: "per_1",
                                  form: "add", with: { _, info in try opener.open(value, info: info) })
        }
        _ = try open(a)
        #expect(!opener.isInvalidated)
        #expect(throws: ConfirmFormatError.open) { _ = try open(a) }
        #expect(opener.isInvalidated, "a second open of the same string is an error, which ends it")

        let again = try await phone.keyring.provider.unlockBatchOpener(phone.record, reason: "Move", bundles: [a, b])
        let open2 = { (value: String) throws -> DeviceBundle in
            try DeviceBundle.open(value, agree: phone.record.agreePublic, bundleKey: phone.record.bundlePublic,
                                  hub: Self.origin.string, module: "vault", account: "acc_1", person: "per_1",
                                  form: "add", with: { _, info in try again.open(value, info: info) })
        }
        _ = try open2(a)
        _ = try open2(b)
        #expect(again.isInvalidated, "ended after the last one")
    }

    @Test func itEndsAfterItsLifetime() throws {
        let phone = Self.phone()
        let a = try Self.seal(phone)
        let clock = ExportClock(Date(timeIntervalSince1970: 1_000_000))
        let agree = try P256.KeyAgreement.PrivateKey(rawRepresentation: phone.record.agreeBlob)
        let ended = ExportFlag()
        let opener = DeviceBatchOpener(bundles: [a], open: { try ConfirmFormat.open($0, with: agree, info: $1) },
                                       invalidate: { ended.set() }, now: { clock.now })
        clock.advance(DeviceBatchOpener.lifetime)
        #expect(throws: DeviceKeyError.invalidated) { _ = try opener.open(a, info: Data()) }
        #expect(opener.isInvalidated && ended.isSet, "the Face ID's context is invalidated with it")
    }

    @Test func anOpenErrorEndsIt() throws {
        let phone = Self.phone()
        let a = try Self.seal(phone)
        let b = try Self.seal(phone)
        let agree = try P256.KeyAgreement.PrivateKey(rawRepresentation: phone.record.agreeBlob)
        let opener = DeviceBatchOpener(bundles: [a, b], open: { try ConfirmFormat.open($0, with: agree, info: $1) })
        // A listed string with the wrong info does not open: the opener ends, and the other one stays shut.
        #expect(throws: (any Error).self) { _ = try opener.open(a, info: Data("wrong".utf8)) }
        #expect(opener.isInvalidated)
        #expect(throws: DeviceKeyError.invalidated) { _ = try opener.open(b, info: Data()) }
    }

    @Test func openBundlesEndsTheOpenerAndReportsEachItem() async throws {
        let phone = Self.phone()
        let a = try Self.seal(phone)
        // Another person's bundle passes nothing: its result fails, after which the opener is ended.
        let other = try Self.seal(phone, person: "per_2")
        let results = try await openAll(phone, [a, other])
        #expect((try? results[0].get()) != nil)
        #expect((try? results[1].get()) == nil)
    }

    @Test func noBundlesOrTooManyAskForNoFaceID() async throws {
        let phone = Self.phone()
        await #expect(throws: DeviceKeyError.failed) { _ = try await self.openAll(phone, []) }
        let a = try Self.seal(phone)
        let many = (0...DeviceBatchOpener.maxBundles).map { _ in a }
        await #expect(throws: DeviceKeyError.failed) { _ = try await self.openAll(phone, many) }
        #expect(phone.verifier.count == 0)
    }

    @Test func aCancelledFaceIDOpensNothing() async throws {
        let phone = Self.phone()
        phone.verifier.cancels = true
        let a = try Self.seal(phone)
        await #expect(throws: DeviceKeyError.cancelled) { _ = try await self.openAll(phone, [a]) }
    }

    // MARK: Mapping

    @Test func anOpenedBundleMapsToACredential() throws {
        let opened = DeviceBundle(values: ["password": "hunter2", "login": "alice@example.com"],
                                  bound: ["site": "https://a.example/login", "alias": "a.example"])
        let item = Self.item("r1", "v")
        let c = try ExportMap.credential(item, export: Self.mapping, opened: opened).get()
        #expect(c == ExportCredential(title: "a.example", note: "From the vault", username: "alice@example.com",
                                      password: "hunter2", urls: [URL(string: "https://a.example/login")!]))
        // A username bound as text, none at all.
        let bound = DeviceBundle(values: ["password": "p"],
                                 bound: ["site": "a.example", "login": "bella", "alias": "a.example"])
        #expect(try ExportMap.credential(item, export: Self.mapping, opened: bound).get().username == "bella")
        var noUser = Self.mapping
        noUser.username = nil
        #expect(try ExportMap.credential(item, export: noUser, opened: opened).get().username == "")
    }

    @Test func aMissingPasswordOrWebsiteOrAnExpectMismatchIsSkipped() {
        let item = Self.item("r1", "v", expect: ["alias": "a.example"])
        let reason = { (b: DeviceBundle, i: TabExportItem) in
            ExportMap.credential(i, export: Self.mapping, opened: b).failure?.reason
        }
        #expect(reason(DeviceBundle(values: ["login": "a"], bound: ["site": "a.example", "alias": "a.example"]), item)
            == .noPassword)
        #expect(reason(DeviceBundle(values: ["password": ""], bound: ["site": "a.example", "alias": "a.example"]),
                       item) == .noPassword)
        #expect(reason(DeviceBundle(values: ["password": "p"], bound: ["site": "ftp://a.example", "alias": "a.example"]),
                       item) == .noWebsite)
        #expect(reason(DeviceBundle(values: ["password": "p"], bound: ["alias": "a.example"]), item) == .noWebsite)
        #expect(reason(DeviceBundle(values: ["password": "p"], bound: ["site": "a.example", "alias": "b.example"]),
                       item) == .mismatch)
        // Compared as bytes: a canonically equivalent alias is another alias.
        let composed = Self.item("r1", "v", expect: ["alias": "caf\u{E9}"])
        #expect(reason(DeviceBundle(values: ["password": "p"], bound: ["site": "a.example", "alias": "cafe\u{301}"]),
                       composed) == .mismatch)
    }

    @Test func theWebsiteIsNeverASealedValue() {
        let item = Self.item("r1", "v")
        // A mapping whose `url` names a sealed field: the generated password must not become a website.
        let sealedSite = ExportMapping(forms: ["add"], url: "secret", username: "login", password: "password")
        let opened = DeviceBundle(values: ["password": "p", "secret": "abcdef-GHijkl-mn0pqr"],
                                  bound: ["alias": "a.example"])
        #expect(ExportMap.credential(item, export: sealedSite, opened: opened).failure?.reason == .notMade)
        // Sealed under the website's own key: refused even with a bound copy.
        let both = DeviceBundle(values: ["password": "p", "site": "b.example"],
                                bound: ["site": "a.example", "alias": "a.example"])
        #expect(ExportMap.credential(item, export: Self.mapping, opened: both).failure?.reason == .notMade)
        // The same field twice is refused after Face ID too.
        let twice = ExportMapping(forms: ["add"], url: "site", username: "password", password: "password")
        let good = DeviceBundle(values: ["password": "p"], bound: ["site": "a.example", "alias": "a.example"])
        #expect(ExportMap.credential(item, export: twice, opened: good).failure?.reason == .notMade)
    }

    @Test func addressesAreSplitCheckedAndCapped() {
        let urls = { (text: String) in ExportMap.urls(text).map(\.absoluteString) }
        #expect(urls("example.com") == ["https://example.com"])
        #expect(urls("https://a.example, b.example  https://a.example\nhttp://c.example") == [
            "https://a.example", "https://b.example"])
        #expect(urls("http://localhost:8080 http://127.0.0.1/x http://[::1]:3000 http://10.0.0.1") == [
            "http://localhost:8080", "http://127.0.0.1/x", "http://[::1]:3000"])
        #expect(urls("https://user:pw@a.example javascript:alert(1) https:// ,,  ").isEmpty)
        #expect(urls("a.example:8443/login") == ["https://a.example:8443/login"])
        #expect(urls((1...8).map { "s\($0).example" }.joined(separator: " ")).count == ExportMap.maxURLs)
    }
}

/// A clock tests move by hand.
final class ExportClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date
    init(_ start: Date) { current = start }
    var now: Date { lock.withLock { current } }
    func advance(_ seconds: TimeInterval) { lock.withLock { current = current.addingTimeInterval(seconds) } }
}

/// A flag set once.
final class ExportFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var value = false
    func set() { lock.withLock { value = true } }
    var isSet: Bool { lock.withLock { value } }
}

private extension Result {
    var failure: Failure? {
        if case .failure(let error) = self { return error }
        return nil
    }
}
