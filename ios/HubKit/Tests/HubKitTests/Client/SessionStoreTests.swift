import Foundation
import Security
import Testing
@testable import HubKit

/// A Keychain in memory that keeps the attributes it was given, to look at the exact queries.
final class RecordingKeychain: KeychainBackend, @unchecked Sendable {
    private let lock = NSLock()
    private(set) var items: [String: [String: Any]] = [:]
    private(set) var queries: [[String: Any]] = []

    private func key(_ q: [String: Any]) -> String {
        "\(q[kSecAttrService as String] ?? "")|\(q[kSecAttrAccount as String] ?? "")"
    }

    func add(_ attributes: [String: Any]) -> OSStatus {
        lock.withLock {
            queries.append(attributes)
            if items[key(attributes)] != nil { return errSecDuplicateItem }
            items[key(attributes)] = attributes
            return errSecSuccess
        }
    }

    func update(_ query: [String: Any], _ attributes: [String: Any]) -> OSStatus {
        lock.withLock {
            queries.append(query)
            guard var item = items[key(query)] else { return errSecItemNotFound }
            item.merge(attributes) { _, new in new }
            items[key(query)] = item
            return errSecSuccess
        }
    }

    func copyData(_ query: [String: Any]) -> (OSStatus, Data?) {
        lock.withLock {
            queries.append(query)
            guard let item = items[key(query)] else { return (errSecItemNotFound, nil) }
            return (errSecSuccess, item[kSecValueData as String] as? Data)
        }
    }

    func delete(_ query: [String: Any]) -> OSStatus {
        lock.withLock {
            queries.append(query)
            return items.removeValue(forKey: key(query)) == nil ? errSecItemNotFound : errSecSuccess
        }
    }

    func setRaw(service: String, account: String, data: Data) {
        lock.withLock {
            items["\(service)|\(account)"] = [kSecValueData as String: data]
        }
    }

    var allItems: [[String: Any]] { lock.withLock { Array(items.values) } }
}

@Suite("Session tokens in the Keychain")
struct SessionStoreTests {
    let origin = HubOrigin("https://hub.example.org")!
    func session(_ token: String = tokenA, person: String = "per_alice22222222222") -> StoredSession {
        StoredSession(origin: origin, personID: person, sessionID: "ses_phone22222222222", token: token,
                      expiresAt: Date(timeIntervalSince1970: 1_800_000_000))
    }

    @Test func anItemIsAGenericPasswordOfThisDeviceOnlyPerOriginAndPerson() throws {
        let kc = RecordingKeychain()
        let store = KeychainSessionStore(service: "test.service", keychain: kc)
        try store.save(session())
        let item = try #require(kc.allItems.first)
        #expect(item[kSecClass as String] as! CFString == kSecClassGenericPassword)
        #expect(item[kSecAttrService as String] as? String == "test.service")
        #expect(item[kSecAttrAccount as String] as? String == "https://hub.example.org per_alice22222222222")
        #expect(item[kSecAttrAccessible as String] as! CFString == kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly)
        #expect((item[kSecAttrSynchronizable as String] as? Bool) == false)
        // Every query names the item as not synchronizable.
        for q in kc.queries { #expect((q[kSecAttrSynchronizable as String] as? Bool) == false) }

        #expect(try store.session(origin: origin, personID: "per_alice22222222222") == session())
        #expect(try store.session(origin: origin, personID: "per_bob") == nil)
        #expect(try store.session(origin: HubOrigin("https://demo.example.net")!, personID: "per_alice22222222222") == nil)
    }

    @Test func savingAgainReplacesAndDeleteRemoves() throws {
        let kc = RecordingKeychain()
        let store = KeychainSessionStore(service: "test.service", keychain: kc)
        try store.save(session(tokenA))
        try store.save(session(tokenB))
        #expect(kc.allItems.count == 1)
        #expect(try store.session(origin: origin, personID: "per_alice22222222222")?.token == tokenB)
        try store.delete(origin: origin, personID: "per_alice22222222222")
        try store.delete(origin: origin, personID: "per_alice22222222222") // no error when there is none
        #expect(kc.allItems.isEmpty)
    }

    @Test func anUnreadableItemIsDropped() throws {
        let kc = RecordingKeychain()
        let store = KeychainSessionStore(service: "test.service", keychain: kc)
        kc.setRaw(service: "test.service", account: "https://hub.example.org per_x", data: Data("garbage".utf8))
        #expect(try store.session(origin: origin, personID: "per_x") == nil)
        #expect(kc.allItems.isEmpty)
    }

    @Test func theSecretNeverPrints() {
        #expect(!session().description.contains(tokenA))
        let t = SessionToken(id: "ses_a", token: tokenA, expiresAt: Date(), idleTimeoutSeconds: 1)
        #expect(!t.description.contains(tokenA))
        #expect(!"\(t)".contains(tokenA))
    }

    @Test func tokenShape() {
        #expect(SessionToken.isWellFormed(tokenA))
        #expect(!SessionToken.isWellFormed(String(tokenA.dropLast())))
        #expect(!SessionToken.isWellFormed(String(tokenA.dropLast()) + "="))
        #expect(!SessionToken.isWellFormed(String(tokenA.dropLast()) + "é"))
    }

    /// The real Keychain, under a test service whose items are deleted. Runs where the test process may use the
    /// Keychain (a Mac's login keychain); elsewhere it is skipped.
    @Test(.enabled(if: SessionStoreTests.realKeychainUsable()))
    func theRealKeychainRoundTrips() throws {
        let service = "com.devxpro.familyhub.session.test.\(UUID().uuidString)"
        let store = KeychainSessionStore(service: service)
        defer { try? store.delete(origin: origin, personID: "per_alice22222222222") }
        try store.save(session(tokenA))
        try store.save(session(tokenB))
        #expect(try store.session(origin: origin, personID: "per_alice22222222222")?.token == tokenB)
        try store.delete(origin: origin, personID: "per_alice22222222222")
        #expect(try store.session(origin: origin, personID: "per_alice22222222222") == nil)
    }

    static func realKeychainUsable() -> Bool {
        let service = "com.devxpro.familyhub.session.probe.\(UUID().uuidString)"
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
                                kSecAttrAccount as String: "probe",
                                kSecAttrSynchronizable as String: kCFBooleanFalse as Any]
        var add = q
        add[kSecValueData as String] = Data("x".utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(add as CFDictionary, nil)
        SecItemDelete(q as CFDictionary)
        return status == errSecSuccess
    }
}

@Suite("Saved hubs")
struct SavedHubsTests {
    @Test func oneRecordPerOriginTheMostRecentFirst() throws {
        let suite = "hubkit.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hubs = SavedHubs(defaults: defaults)
        let a = HubOrigin("https://hub.example.org")!, b = HubOrigin("https://demo.example.net")!
        hubs.save(SavedHub(origin: a, name: "Family Hub", personID: "per_a", personName: "Alice",
                           lastUsedAt: Date(timeIntervalSince1970: 100)))
        hubs.save(SavedHub(origin: b, name: "Demo", personID: "per_d", personName: "Dana",
                           lastUsedAt: Date(timeIntervalSince1970: 200)))
        #expect(hubs.all().map(\.origin) == [b, a])
        hubs.touch(a, at: Date(timeIntervalSince1970: 300))
        #expect(hubs.current?.origin == a)
        hubs.save(SavedHub(origin: a, name: "Family Hub", personID: "per_c", personName: "Carlos",
                           lastUsedAt: Date(timeIntervalSince1970: 400)))
        #expect(hubs.all().count == 2)
        #expect(hubs.current?.personName == "Carlos")
        // Another instance on the same defaults reads the same.
        #expect(SavedHubs(defaults: defaults).all().map(\.personID) == ["per_c", "per_d"])
        hubs.remove(a)
        #expect(hubs.all().map(\.origin) == [b])
        // Nothing secret in it.
        let raw = String(decoding: defaults.data(forKey: SavedHubs.key) ?? Data(), as: UTF8.self)
        #expect(!raw.contains("token"))
    }
}

@Suite("HubOrigin")
struct HubOriginTests {
    @Test(arguments: [
        ("https://hub.example.org", "https://hub.example.org"),
        ("https://Hub.Example.ORG/", "https://hub.example.org"),
        ("HTTPS://hub.example.org:443", "https://hub.example.org"),
        ("https://hub.example.org:8443", "https://hub.example.org:8443"),
    ])
    func accepted(input: String, normal: String) throws {
        #expect(try #require(HubOrigin(input)).string == normal)
    }

    @Test(arguments: ["http://hub.example.org", "https://hub.example.org/join", "https://u:p@hub.example.org",
                      "https://hub.example.org?x=1", "https://hub.example.org#t=abc", "https://", "hub.example.org",
                      "familyhub://open?hub=x", ""])
    func refused(input: String) {
        #expect(HubOrigin(input) == nil)
    }
}
