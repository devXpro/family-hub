import Foundation
import Testing
@testable import FamilyHub

/// The Info.plist the build produced: the built-in domains, the URL scheme and the keys App Review looks at.
@Suite("App Info")
struct AppInfoTests {
    @Test func builtInDomainsArePlainHosts() {
        let hosts = BuiltInDomains.hosts
        #expect((1...2).contains(hosts.count), "\(hosts)")
        for host in hosts {
            #expect(host.wholeMatch(of: /[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+/) != nil, "\(host)")
        }
        #expect(Set(hosts).count == hosts.count, "\(hosts)")
    }

    @Test func anEmptySlotIsDropped() {
        #expect(BuiltInDomains.hosts(from: ["Hub.Example.org", ""]) == ["hub.example.org"])
        #expect(BuiltInDomains.hosts(from: ["hub.example.org", "demo.example.net"]) == ["hub.example.org", "demo.example.net"])
        #expect(BuiltInDomains.hosts(from: nil).isEmpty)
        #expect(BuiltInDomains.hosts(from: "hub.example.org").isEmpty)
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
