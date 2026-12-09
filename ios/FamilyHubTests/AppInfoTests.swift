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

    /// Calls: PushKit wakes the app for a hub's call; the push device entries live in a Keychain group shared with the
    /// notification extension, named for the team the build is signed by.
    @Test func callsWakeTheAppAndTheSharedGroupIsNamed() {
        #expect(Bundle.main.object(forInfoDictionaryKey: "UIBackgroundModes") as? [String] == ["voip"])
        #expect(PushConfig.sharedKeychainGroup() == "V79UBK43S9.com.devxpro.familyhub.shared")
        let plugins = Bundle.main.builtInPlugInsURL?.appending(path: "FamilyHubNotifications.appex")
        let appex = plugins.flatMap(Bundle.init(url:))
        #expect(appex?.bundleIdentifier == "com.devxpro.familyhub.notify")
        #expect(appex.flatMap { PushConfig.sharedKeychainGroup($0) } == PushConfig.sharedKeychainGroup())
    }

    /// The watch app rides inside the iPhone app: standalone, PushKit's background mode, the same version, the shared
    /// group's name for its own Keychain, and the 14 languages of its words.
    @Test func theWatchAppIsInside() throws {
        let url = Bundle.main.bundleURL.appending(path: "Watch/FamilyHubWatch.app")
        let watch = try #require(Bundle(url: url))
        let info = watch.infoDictionary ?? [:]
        #expect(watch.bundleIdentifier == PushConfig.watchBundle)
        #expect(info["WKApplication"] as? Bool == true)
        #expect(info["WKCompanionAppBundleIdentifier"] as? String == PushConfig.appBundle)
        #expect(info["WKRunsIndependentlyOfCompanionApp"] as? Bool == true)
        #expect(info["UIBackgroundModes"] as? [String] == ["audio", "voip"])
        #expect(info["CFBundleDisplayName"] as? String == "Family Hub")
        #expect(info["ITSAppUsesNonExemptEncryption"] as? Bool == false)
        for key in ["CFBundleShortVersionString", "CFBundleVersion"] {
            #expect(info[key] as? String == Bundle.main.object(forInfoDictionaryKey: key) as? String, "\(key)")
        }
        #expect(PushConfig.sharedKeychainGroup(watch) == PushConfig.sharedKeychainGroup())
        #expect(Set(watch.localizations).isSuperset(of: LocalizationTests.languages), "\(watch.localizations.sorted())")
    }

    @Test func reviewKeysAreSet() {
        let info = Bundle.main.infoDictionary ?? [:]
        #expect(info["ITSAppUsesNonExemptEncryption"] as? Bool == false)
        #expect(info["NSAppTransportSecurity"] == nil)
        #expect(info["UIDeviceFamily"] as? [Int] == [1])
    }
}
