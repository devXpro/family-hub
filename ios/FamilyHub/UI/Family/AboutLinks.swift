import Foundation

/// The "About" group of the Family tab: where the privacy policy and the support page live (App Review 5.1.1(i): the
/// policy must be reachable inside the app), and the app's version. The addresses are written here and nowhere else.
enum AboutLink: String, CaseIterable, Identifiable {
    case privacyPolicy
    case support

    var id: String { rawValue }

    var url: URL {
        switch self {
        case .privacyPolicy: Self.site.appending(path: "privacy/")
        case .support: Self.site.appending(path: "support/")
        }
    }

    /// The app's public website.
    private static let site = URL(string: "https://familyhub.devxpro.net/")!

    /// «1.0.0 (7)»: the marketing version and the build, read from the bundle.
    static func versionText(_ bundle: Bundle = .main) -> String {
        let version = bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "?"
        let build = bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "?"
        return "\(version) (\(build))"
    }
}
