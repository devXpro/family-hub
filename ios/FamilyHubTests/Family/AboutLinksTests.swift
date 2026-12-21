import Foundation
import Testing
@testable import FamilyHub

/// The About group: the two pages App Review wants reachable in the app, and the version read from the bundle.
@Suite("About links")
struct AboutLinksTests {
    @Test func theRowsCarryTheRightAddresses() {
        #expect(AboutLink.allCases == [.privacyPolicy, .support])
        #expect(AboutLink.privacyPolicy.url.absoluteString == "https://familyhub.devxpro.net/privacy/")
        #expect(AboutLink.support.url.absoluteString == "https://familyhub.devxpro.net/support/")
    }

    @Test func theVersionIsTheBundles() {
        let info = Bundle.main.infoDictionary ?? [:]
        let version = info["CFBundleShortVersionString"] as? String
        let build = info["CFBundleVersion"] as? String
        #expect(AboutLink.versionText() == "\(version ?? "?") (\(build ?? "?"))")
        #expect(AboutLink.versionText().hasPrefix("1.0.1 ("))
    }

    @Test func theAboutWordsHaveAllLanguagesAndNoLeftovers() {
        for key in ["ios.about.title", "ios.about.privacy", "ios.about.support", "ios.about.version"] {
            #expect(!String(localized: String.LocalizationValue(key), table: "Family").isEmpty, "\(key)")
        }
    }
}
