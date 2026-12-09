import Foundation
@testable import HubKit
import Security
import Testing

/// The notifications a device already handled: a duplicate is not shown, acted on or rung twice.
@Suite("Push: seen notifications")
struct PushSeenTests {
    static let hub = HubOrigin("https://hub.example.com")!
    static let other = HubOrigin("https://other.example.org")!
    static let t0 = Date(timeIntervalSince1970: 1_765_357_200)

    @Test func aKeyIsFirstOnceUntilItExpires() {
        let store = InMemoryPushSeenStore()
        let key = PushSeen.key(origin: Self.hub, id: "ntf_1")
        let until = Self.t0.addingTimeInterval(PushSeen.alertWindow)
        #expect(store.markFirst(key, until: until, now: Self.t0))
        #expect(!store.markFirst(key, until: until, now: Self.t0.addingTimeInterval(60)))
        #expect(!store.markFirst(key, until: until, now: Self.t0.addingTimeInterval(PushSeen.alertWindow - 1)))
        #expect(store.markFirst(key, until: until.addingTimeInterval(PushSeen.alertWindow),
                                now: Self.t0.addingTimeInterval(PushSeen.alertWindow + 1)))
    }

    @Test func theKeyNamesTheHubAndTheIDOnlyHashed() {
        let a = PushSeen.key(origin: Self.hub, id: "ntf_1")
        #expect(a == PushSeen.key(origin: Self.hub, id: "ntf_1"))
        #expect(a != PushSeen.key(origin: Self.other, id: "ntf_1"), "another hub's id is another key")
        #expect(a != PushSeen.key(origin: Self.hub, id: "ntf_2"))
        #expect(a.count == 32 && !a.contains("ntf") && !a.contains("example"))
    }

    @Test func theListStaysBounded() {
        var list: [String: Int64] = [:]
        for i in 0..<300 {
            _ = PushSeen.mark(&list, key: "k\(i)", until: Self.t0.addingTimeInterval(Double(1000 + i)), now: Self.t0,
                              capacity: 256)
        }
        #expect(list.count == 256)
        #expect(list["k0"] == nil, "the key that expires first goes")
        #expect(list["k299"] != nil)
        // Expired keys go before the capacity counts.
        _ = PushSeen.mark(&list, key: "late", until: Self.t0.addingTimeInterval(9000),
                          now: Self.t0.addingTimeInterval(2000))
        #expect(list.count == 1)
    }

    // MARK: Against the Mac's login keychain

    @Test func theKeychainItemIsSharedAndNeverSynchronized() {
        let store = KeychainPushSeenStore(list: "alerts", accessGroup: "ABCDE12345.com.devxpro.familyhub.shared")
        let q = store.query()
        #expect(q[kSecAttrService as String] as? String == "com.devxpro.familyhub.push.seen")
        #expect(q[kSecAttrAccount as String] as? String == "alerts")
        #expect(q[kSecAttrAccessGroup as String] as? String == "ABCDE12345.com.devxpro.familyhub.shared")
        #expect(q[kSecUseDataProtectionKeychain as String] as? Bool == true)
        #expect((q[kSecAttrSynchronizable as String] as CFTypeRef?).map { CFEqual($0, kCFBooleanFalse) } == true)
    }

    @Test(.enabled(if: KeychainAppKeyStoreTests.loginKeychainWorks,
                   "the login keychain does not take items from the test runner"))
    func aListPersistsInTheKeychain() {
        let service = "HubKitTests.seen.\(UUID().uuidString)"
        let store = KeychainPushSeenStore(list: "taps", accessGroup: nil, service: service,
                                          usesDataProtectionKeychain: false)
        defer { store.delete() }
        let key = PushSeen.key(origin: Self.hub, id: "ntf_1")
        let until = Self.t0.addingTimeInterval(60)
        #expect(store.markFirst(key, until: until, now: Self.t0))
        // Another process (the extension, a later launch) reads the same item.
        let again = KeychainPushSeenStore(list: "taps", accessGroup: nil, service: service,
                                          usesDataProtectionKeychain: false)
        #expect(!again.markFirst(key, until: until, now: Self.t0.addingTimeInterval(1)))
        let otherList = KeychainPushSeenStore(list: "calls", accessGroup: nil, service: service,
                                              usesDataProtectionKeychain: false)
        defer { otherList.delete() }
        #expect(otherList.markFirst(key, until: until, now: Self.t0), "each list is its own")
    }
}
