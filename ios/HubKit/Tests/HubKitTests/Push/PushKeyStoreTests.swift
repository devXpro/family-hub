import Foundation
@testable import HubKit
import Security
import Testing

@Suite("Push: device entries and their store")
struct PushKeyStoreTests {
    static let hub = HubOrigin("https://hub.example.com")!
    static let other = HubOrigin("https://other.example.org")!

    // MARK: The entry

    @Test func aNewEntryHasARandomIDAndKey() {
        let a = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        let b = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        #expect(PushDeviceEntry.isDeviceID(a.deviceID))
        #expect(a.deviceID.count == 24)
        #expect(a.sealKey.count == 32)
        #expect(a.deviceID != b.deviceID)
        #expect(a.sealKey != b.sealKey)
        #expect(a.secret == nil && !a.isRegistered)
    }

    @Test func deviceIDsFollowTheHubsPattern() {
        #expect(PushDeviceEntry.isDeviceID("dAlice-iPhone-000001"))
        #expect(PushDeviceEntry.isDeviceID(String(repeating: "a", count: 16)))
        #expect(PushDeviceEntry.isDeviceID(String(repeating: "_", count: 64)))
        #expect(!PushDeviceEntry.isDeviceID(String(repeating: "a", count: 15)))
        #expect(!PushDeviceEntry.isDeviceID(String(repeating: "a", count: 65)))
        #expect(!PushDeviceEntry.isDeviceID("dAlice.iPhone.000001"))
        #expect(!PushDeviceEntry.isDeviceID("dAlice/iPhone/000001"))
        #expect(!PushDeviceEntry.isDeviceID("dАlice-iPhone-000001"), "a Cyrillic letter")
    }

    @Test func anEntryRefusesABadIDKeyOrPerson() {
        #expect(PushDeviceEntry(deviceID: "short", origin: Self.hub, personID: "p", platform: .ios,
                                sealKey: Data(count: 32)) == nil)
        #expect(PushDeviceEntry(deviceID: "dAlice-iPhone-000001", origin: Self.hub, personID: "p", platform: .ios,
                                sealKey: Data(count: 31)) == nil)
        #expect(PushDeviceEntry(deviceID: "dAlice-iPhone-000001", origin: Self.hub, personID: "", platform: .ios,
                                sealKey: Data(count: 32)) == nil)
    }

    @Test func anEntryTravelsAsJSONAndPrintsNoSecret() throws {
        var e = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .watchos)
        e.secret = String(repeating: "S", count: 43)
        let data = try JSONEncoder().encode(e)
        let obj = jsonObject(data)
        #expect(Set(obj.keys) == ["device_id", "origin", "person_id", "platform", "seal_key", "secret"])
        #expect(obj["origin"] as? String == "https://hub.example.com")
        #expect(obj["platform"] as? String == "watchos")
        #expect(obj["seal_key"] as? String == e.sealKey.base64EncodedString())
        #expect(try JSONDecoder().decode(PushDeviceEntry.self, from: data) == e)
        #expect(!e.description.contains(e.secret!))
        #expect(!e.description.contains(e.sealKey.base64EncodedString()))
    }

    @Test func aMalformedEntryDoesNotDecode() throws {
        let e = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        var obj = jsonObject(try JSONEncoder().encode(e))
        obj["seal_key"] = Data(count: 16).base64EncodedString()
        #expect(throws: DecodingError.self) {
            try JSONDecoder().decode(PushDeviceEntry.self, from: JSONSerialization.data(withJSONObject: obj))
        }
        obj = jsonObject(try JSONEncoder().encode(e))
        obj["device_id"] = "x"
        #expect(throws: DecodingError.self) {
            try JSONDecoder().decode(PushDeviceEntry.self, from: JSONSerialization.data(withJSONObject: obj))
        }
        obj = jsonObject(try JSONEncoder().encode(e))
        obj["origin"] = "http://hub.example.com"
        #expect(throws: DecodingError.self) {
            try JSONDecoder().decode(PushDeviceEntry.self, from: JSONSerialization.data(withJSONObject: obj))
        }
    }

    // MARK: The store's behaviour (in memory)

    @Test func makeEntryKeepsOnePerHubPersonAndPlatform() throws {
        let store = InMemoryPushKeyStore()
        let phone = try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .ios)
        #expect(try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .ios) == phone)
        let watch = try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .watchos)
        let elsewhere = try store.makeEntry(origin: Self.other, personID: "per_alice", platform: .ios)
        let bob = try store.makeEntry(origin: Self.hub, personID: "per_bob", platform: .ios)
        #expect(Set([phone, watch, elsewhere, bob].map(\.deviceID)).count == 4)
        #expect(Set(try store.entries(origin: Self.hub, personID: "per_alice")) == [phone, watch])
        #expect(try store.entry(origin: Self.hub, personID: "per_alice", platform: .watchos) == watch)
        #expect(try store.entry(deviceID: elsewhere.deviceID)?.origin == Self.other)

        var registered = phone
        registered.secret = "secret"
        try store.save(registered)
        #expect(try store.entry(deviceID: phone.deviceID)?.secret == "secret")

        try store.deleteEntries(origin: Self.hub)
        #expect(try store.allEntries() == [elsewhere])
        try store.delete(deviceID: elsewhere.deviceID)
        try store.delete(deviceID: elsewhere.deviceID)
        #expect(try store.allEntries().isEmpty)
    }

    // MARK: The Keychain store's items

    @Test func anEntryIsAThisDeviceOnlyItemReadableAfterTheFirstUnlock() throws {
        let store = KeychainPushKeyStore(accessGroup: "ABCDE12345.com.devxpro.familyhub.shared")
        #expect(store.service == "com.devxpro.familyhub.push")
        var e = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        e.secret = "s3cret"
        let q = store.itemQuery(e.deviceID)
        #expect(q[kSecClass as String] as? String == kSecClassGenericPassword as String)
        #expect(q[kSecAttrService as String] as? String == "com.devxpro.familyhub.push")
        #expect(q[kSecAttrAccount as String] as? String == e.deviceID)
        #expect(q[kSecAttrSynchronizable as String] as? Bool == false)
        #expect(q[kSecUseDataProtectionKeychain as String] as? Bool == true)
        #expect(q[kSecAttrAccessGroup as String] as? String == "ABCDE12345.com.devxpro.familyhub.shared")

        let attrs = try store.attributes(of: e)
        #expect(attrs[kSecAttrAccessible as String] as? String
            == kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        #expect(Set(attrs.keys) == Set([kSecAttrGeneric, kSecValueData, kSecAttrAccessible].map { $0 as String }))
        let record = jsonObject(try #require(attrs[kSecAttrGeneric as String] as? Data))
        #expect(record as NSDictionary == ["v": 1, "device_id": e.deviceID, "origin": "https://hub.example.com",
                                           "person_id": "per_alice", "platform": "ios"] as NSDictionary)
        let secret = try #require(attrs[kSecValueData as String] as? Data)
        #expect(try JSONDecoder().decode(PushDeviceEntry.self, from: secret) == e)

        #expect(KeychainPushKeyStore().baseQuery()[kSecAttrAccessGroup as String] == nil)
    }

    @Test func anItemThatIsNotARecordIsSkipped() throws {
        let e = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        let generic = try #require(try KeychainPushKeyStore().attributes(of: e)[kSecAttrGeneric as String] as? Data)
        func attributes(_ account: String, _ data: Data?) -> [String: Any] {
            var a: [String: Any] = [kSecAttrAccount as String: account]
            if let data { a[kSecAttrGeneric as String] = data }
            return a
        }
        #expect(KeychainPushKeyStore.record(from: attributes(e.deviceID, generic))?.deviceID == e.deviceID)
        #expect(KeychainPushKeyStore.record(from: attributes("another-device-0001", generic)) == nil)
        #expect(KeychainPushKeyStore.record(from: attributes(e.deviceID, Data("{}".utf8))) == nil)
        #expect(KeychainPushKeyStore.record(from: attributes(e.deviceID, nil)) == nil)
        var v2 = jsonObject(generic)
        v2["v"] = 2
        #expect(KeychainPushKeyStore.record(from: attributes(e.deviceID, try JSONSerialization.data(withJSONObject: v2))) == nil)
    }

    // MARK: Against the Mac's login keychain

    static func loginKeychainStore() -> KeychainPushKeyStore {
        KeychainPushKeyStore(service: "HubKitTests.push.\(UUID().uuidString)", accessGroup: nil,
                             usesDataProtectionKeychain: false)
    }

    @Test(.enabled(if: KeychainAppKeyStoreTests.loginKeychainWorks,
                   "the login keychain does not take items from the test runner"))
    func entriesRoundTripThroughTheKeychain() throws {
        let store = Self.loginKeychainStore()
        defer { for e in (try? store.allEntries()) ?? [] { try? store.delete(deviceID: e.deviceID) } }
        #expect(try store.allEntries().isEmpty)
        #expect(try store.entry(deviceID: "dAlice-iPhone-000001") == nil)

        let phone = try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .ios)
        let watch = try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .watchos)
        let elsewhere = try store.makeEntry(origin: Self.other, personID: "per_alice", platform: .ios)
        #expect(try store.makeEntry(origin: Self.hub, personID: "per_alice", platform: .ios) == phone)
        #expect(try store.entry(deviceID: phone.deviceID) == phone)
        #expect(Set(try store.entries(origin: Self.hub, personID: "per_alice")) == [phone, watch])
        #expect(Set(try store.allEntries()) == [phone, watch, elsewhere])

        var registered = phone
        registered.secret = String(repeating: "x", count: 43)
        try store.save(registered)
        #expect(try store.entry(deviceID: phone.deviceID)?.secret == registered.secret)

        try store.deleteEntries(origin: Self.hub)
        #expect(try store.allEntries() == [elsewhere])
        try store.delete(deviceID: elsewhere.deviceID)
        try store.delete(deviceID: elsewhere.deviceID)
        #expect(try store.allEntries().isEmpty)
    }
}
