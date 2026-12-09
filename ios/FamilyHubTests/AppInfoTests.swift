import Foundation
import Testing
@testable import FamilyHub

/// The Info.plist the build produced: no built-in domains, the URL scheme and the keys App Review looks at.
@Suite("App Info")
struct AppInfoTests {
    /// No domain is built into the app any more (app connect works with every hub through its own page).
    @Test func noDomainIsBuiltIn() {
        let info = Bundle.main.infoDictionary ?? [:]
        #expect(info["FHBuiltInDomains"] == nil)
        #expect(!info.keys.contains { $0.hasPrefix("FH") }, "\(info.keys.sorted())")
    }

    @Test func theVersionIsTwoOhOne() {
        #expect(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String == "0.2.1")
    }

    @Test func familyhubLinksOpenTheApp() throws {
        let types = try #require(Bundle.main.object(forInfoDictionaryKey: "CFBundleURLTypes") as? [[String: Any]])
        let schemes = types.flatMap { $0["CFBundleURLSchemes"] as? [String] ?? [] }
        #expect(schemes == ["familyhub"])
    }

    @Test func reviewKeysAreSet() {
        let info = Bundle.main.infoDictionary ?? [:]
        #expect(info["ITSAppUsesNonExemptEncryption"] as? Bool == false)
        #expect(info["NSAppTransportSecurity"] == nil)
        #expect(info["UIDeviceFamily"] as? [Int] == [1])
    }
}
