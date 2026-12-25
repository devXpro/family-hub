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
        #expect(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String == "1.2.0")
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

    /// The credential provider extension that Credential Exchange needs rides inside the app: an AutoFill extension
    /// that declares the exchange's version 1.0, with the app's version and its words in every language.
    @Test func theCredentialsExtensionIsInside() throws {
        let url = try #require(Bundle.main.builtInPlugInsURL?.appending(path: "FamilyHubCredentials.appex"))
        let appex = try #require(Bundle(url: url))
        #expect(appex.bundleIdentifier == "com.devxpro.familyhub.credentials")
        let ext = try #require(appex.object(forInfoDictionaryKey: "NSExtension") as? [String: Any])
        #expect(ext["NSExtensionPointIdentifier"] as? String == "com.apple.authentication-services-credential-provider-ui")
        let caps = (ext["NSExtensionAttributes"] as? [String: Any])?["ASCredentialProviderExtensionCapabilities"]
            as? [String: Any]
        #expect(caps?["SupportsCredentialExchange"] as? Bool == true)
        #expect(caps?["SupportedCredentialExchangeVersions"] as? [String] == ["1.0"])
        #expect(appex.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
            == Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String)
        #expect(Set(appex.localizations).isSuperset(of: ["en", "ru", "uk", "de", "pl", "ar", "zh-Hans", "zh-Hant"]),
                "\(appex.localizations)")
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
        // The alerts' fallback words, looked up in the watch app's bundle for a push its extension cannot open.
        #expect(watch.localizedString(forKey: "PUSH_TITLE", value: "?", table: nil) == "Family Hub")
        #expect(watch.localizedString(forKey: "PUSH_BODY", value: "?", table: nil)
            == Bundle.main.localizedString(forKey: "PUSH_BODY", value: "!", table: nil))
    }

    /// The watch's Notification Service Extension rides inside the watch app: its bundle, the shared group's name for
    /// the watch's Keychain, the app's version.
    @Test func theWatchsExtensionIsInside() throws {
        let watchURL = Bundle.main.bundleURL.appending(path: "Watch/FamilyHubWatch.app")
        let watch = try #require(Bundle(url: watchURL))
        let appex = try #require(watch.builtInPlugInsURL.flatMap {
            Bundle(url: $0.appending(path: "FamilyHubWatchNotifications.appex"))
        })
        let info = appex.infoDictionary ?? [:]
        #expect(appex.bundleIdentifier == "com.devxpro.familyhub.watchkitapp.notify")
        #expect((info["NSExtension"] as? [String: Any])?["NSExtensionPointIdentifier"] as? String
            == "com.apple.usernotifications.service")
        #expect(PushConfig.sharedKeychainGroup(appex) == PushConfig.sharedKeychainGroup())
        for key in ["CFBundleShortVersionString", "CFBundleVersion"] {
            #expect(info[key] as? String == Bundle.main.object(forInfoDictionaryKey: key) as? String, "\(key)")
        }
    }

    @Test func reviewKeysAreSet() {
        let info = Bundle.main.infoDictionary ?? [:]
        #expect(info["ITSAppUsesNonExemptEncryption"] as? Bool == false)
        #expect(info["NSAppTransportSecurity"] == nil)
        #expect(info["UIDeviceFamily"] as? [Int] == [1])
    }
}
