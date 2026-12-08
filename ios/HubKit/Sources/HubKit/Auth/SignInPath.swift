import Foundation

/// A hub that may use the platform's passkeys: its origin is exactly `https://<built-in domain>` (the default port)
/// and its RP ID is that host. Only `SignInPath` makes one, so `PlatformPasskeys` cannot be built for any other pair.
public struct BuiltInRelyingParty: Sendable, Hashable {
    /// The hub's origin: `https://<rpID>`.
    public let origin: HubOrigin
    /// The RP ID: the origin's host, one of the app's built-in domains.
    public let rpID: String

    init(origin: HubOrigin, rpID: String) {
        self.origin = origin
        self.rpID = rpID
    }
}

/// Which of the two sign-in paths a hub uses (`docs/NATIVE.md`, "Domains built into the app"; WORKPLAN §1): the
/// app's decision, from the hub's verified origin and its RP ID together.
///
/// The system's passkeys of a domain are bound to that domain only because the app tells the system which site it is
/// talking to. A hub must therefore never be able to pick the platform path by naming a built-in domain: the platform
/// path is taken only for the built-in domain's own exact origin.
public enum SignInPath: Sendable, Equatable {
    /// Apple's passkeys from the Passwords app (`PlatformPasskeys`): the hub's origin is exactly
    /// `https://<built-in domain>`, with no other port, and its RP ID is that host. Carries the checked pair.
    case platformPasskeys(BuiltInRelyingParty)
    /// The app's own key for the hub (`AppAuthenticator`): every other hub.
    case appAuthenticator

    /// - Parameters:
    ///   - origin: the hub's origin, the one discovery verified (`public_url` equal to the link's origin).
    ///   - rpID: the hub's RP ID (discovery's `gatekeeper.rp_id`).
    ///   - builtInDomains: the app's built-in hosts, which the app reads from its Info.plist (`FHBuiltInDomains`) and
    ///     passes in. Compared whole and without regard to case: a subdomain of a built-in host is not built in.
    public init(origin: HubOrigin, rpID: String, builtInDomains: [String]) {
        let builtIn = origin.port == nil && origin.host == rpID
            && builtInDomains.contains { $0.lowercased() == origin.host }
        self = builtIn ? .platformPasskeys(BuiltInRelyingParty(origin: origin, rpID: rpID)) : .appAuthenticator
    }
}
