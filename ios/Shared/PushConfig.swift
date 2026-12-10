import Foundation
import HubKit

/// The fixed names of the app's pushes (docs/PUSH.md): its bundle (a push is sealed for it), the Keychain group the
/// device entries live in, and the APNs environment of the running build.
enum PushConfig {
    /// The iPhone app's bundle: the hub's `FH_APP_BUNDLES` default for `ios`, and part of every push's associated data.
    static let appBundle = "com.devxpro.familyhub"

    /// The watch app's bundle: the hub's `FH_APP_BUNDLES` default for `watchos`, the associated data of the watch's
    /// pushes. The iPhone registers the watch's device entries with it.
    static let watchBundle = "com.devxpro.familyhub.watchkitapp"

    /// The Info.plist key that names the Keychain group the app shares with its Notification Service Extension.
    static let sharedGroupKey = "FamilyHubSharedKeychainGroup"

    /// The shared Keychain group (`<team>.com.devxpro.familyhub.shared`), from the Info.plist of the running bundle (the
    /// app's or the extension's); nil when the build did not fill it in.
    static func sharedKeychainGroup(_ bundle: Bundle = .main) -> String? {
        guard let group = bundle.object(forInfoDictionaryKey: sharedGroupKey) as? String,
              !group.isEmpty, !group.hasPrefix("."), !group.contains("$(")
        else { return nil }
        return group
    }

    /// Where the device entries live on this iPhone: the shared Keychain group, readable after the first unlock.
    static func keyStore(_ bundle: Bundle = .main) -> KeychainPushKeyStore {
        KeychainPushKeyStore(accessGroup: sharedKeychainGroup(bundle))
    }

    /// The lists of notifications already handled (`PushSeen`), one per use.
    enum SeenList: String {
        /// The alerts the extension showed (the iPhone's, or the watch's in the watch's own Keychain).
        case alerts
        /// The alerts whose tap the app acted on.
        case taps
        /// The calls that rang (on the iPhone, or on the watch in its own Keychain).
        case calls
    }

    /// A list of notifications already handled, in the shared Keychain group (the extension writes `alerts`).
    static func seenStore(_ list: SeenList, _ bundle: Bundle = .main) -> KeychainPushSeenStore {
        KeychainPushSeenStore(list: list.rawValue, accessGroup: sharedKeychainGroup(bundle))
    }
}

extension PushEnvironment {
    /// The environment of the running app (`detect(profile:)` on the profile embedded in it).
    static var current: PushEnvironment {
        detect(profile: Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision")
            .flatMap { try? Data(contentsOf: $0) })
    }

    /// The sandbox when the provisioning profile's `aps-environment` is `development` (an Xcode device build);
    /// production in every other case. TestFlight and App Store builds carry no `embedded.mobileprovision`, so a missing
    /// profile is production, and so is one that cannot be read. The profile is a signed CMS envelope around an XML
    /// property list, cut out between `<?xml` and `</plist>`: the system has checked the signature already.
    static func detect(profile: Data?) -> PushEnvironment {
        guard let profile,
              let start = profile.range(of: Data("<?xml".utf8)),
              let end = profile.range(of: Data("</plist>".utf8), options: .backwards),
              start.lowerBound < end.upperBound,
              let list = try? PropertyListSerialization.propertyList(from: profile[start.lowerBound..<end.upperBound],
                                                                      format: nil),
              let entitlements = (list as? [String: Any])?["Entitlements"] as? [String: Any]
        else { return .production }
        return entitlements["aps-environment"] as? String == "development" ? .sandbox : .production
    }
}
