import Foundation

/// The hosts built into this build (ios/signing/BuiltInDomains.xcconfig, through the Info.plist key
/// `FHBuiltInDomains`). A hub on one of them signs in with the person's passkey from the Passwords app; every other
/// hub with the app's own key.
enum BuiltInDomains {
    static let infoPlistKey = "FHBuiltInDomains"

    /// The hosts of the main bundle.
    static var hosts: [String] {
        hosts(from: Bundle.main.object(forInfoDictionaryKey: infoPlistKey))
    }

    /// The hosts of an Info.plist value: lowercased, without the empty slot of a one-domain build.
    static func hosts(from value: Any?) -> [String] {
        (value as? [String] ?? [])
            .map { $0.trimmingCharacters(in: .whitespaces).lowercased() }
            .filter { !$0.isEmpty }
    }
}
