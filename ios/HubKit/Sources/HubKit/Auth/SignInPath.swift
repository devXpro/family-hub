import Foundation

/// Which of the two sign-in paths a hub uses (`docs/NATIVE.md`, "Domains built into the app"; WORKPLAN §1): the
/// app's decision, from the hub's RP ID alone.
public enum SignInPath: Sendable, Equatable {
    /// Apple's passkeys from the Passwords app (`PlatformPasskeys`): the RP ID is one of the app's built-in domains.
    case platformPasskeys
    /// The app's own key for the hub (`AppAuthenticator`): every other hub.
    case appAuthenticator

    /// - Parameters:
    ///   - rpID: the hub's RP ID (discovery's `gatekeeper.rp_id`).
    ///   - builtInDomains: the app's built-in hosts, which the app reads from its Info.plist (`FHBuiltInDomains`) and
    ///     passes in. Compared whole and without regard to case: a subdomain of a built-in host is not built in.
    public init(rpID: String, builtInDomains: [String]) {
        let id = rpID.lowercased()
        let builtIn = !id.isEmpty && builtInDomains.contains { $0.lowercased() == id }
        self = builtIn ? .platformPasskeys : .appAuthenticator
    }
}
