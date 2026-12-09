import Foundation
import HubKit

/// The glue between a hub's auth routes and the Face ID step (IA O4–O8, G5, G7): begin → the ceremony → finish,
/// and the app key's pending state settled by the finish's outcome.
///
/// Errors pass through as they come: `PasskeyError` from the ceremony (nothing was sent), `HubError` from the hub.
///
/// The app key (NATIVE.md "Registration"): a new key is pending until the hub's answer. A finish that succeeded keeps it
/// (`commit`, which drops the person's older keys for the hub); a refusal (a 4xx answer: the hub did not take it)
/// deletes it (`discard`); no answer, a 5xx or a malformed answer leave it pending, and the next sign-in prefers it.
@MainActor
enum SignInCoordinator {
    /// Redeems a one-time link (an invite, a device link, a recovery link): `register/begin` with the token →
    /// the ceremony → `register/finish` with the header transport. The client keeps the session.
    ///
    /// - Parameter verification: `.appConnectGrant` only for the device-link token app connect's exchange answered.
    static func register(api: any HubAPI, ceremony: any PasskeyCeremony, token: String, name: String?,
                         accountName: String?, reason: String,
                         verification: AppAuthenticator.RegistrationVerification = .deviceOwner) async throws -> SignedIn {
        let options = try await api.registerBegin(token: token, name: name, accountName: accountName)
        let result = try await ceremony.register(options: options, reason: reason, verification: verification)
        return try await finish(result, ceremony) { try await api.registerFinish(credential: result.credential) }
    }

    /// Signs in (O7, and the one-prompt re-sign-in of G5): `login/begin` (discoverable) → the ceremony →
    /// `login/finish`. When the hub refuses a pending app key with `invalid` (its registration's answer was lost and
    /// the hub never took it), the key is discarded and the sign-in runs once more with the older key.
    static func signIn(api: any HubAPI, ceremony: any PasskeyCeremony, reason: String) async throws -> SignedIn {
        var retried = false
        while true {
            let options = try await api.loginBegin()
            let result = try await ceremony.assert(options: options, reason: reason)
            do {
                return try await finish(result, ceremony) { try await api.loginFinish(credential: result.credential) }
            } catch let error as HubError where error.code == .invalid && result.appKey?.isPending == true && !retried {
                retried = true
            }
        }
    }

    /// Steps up (G7): `stepup/begin` (its `allowCredentials` lists the person's keys) → the ceremony →
    /// `stepup/finish`.
    static func stepUp(api: any HubAPI, ceremony: any PasskeyCeremony, reason: String) async throws {
        let options = try await api.stepUpBegin()
        let result = try await ceremony.assert(options: options, reason: reason)
        _ = try await finish(result, ceremony) { try await api.stepUpFinish(credential: result.credential) }
    }

    /// Runs a finish and settles the app key by its outcome.
    private static func finish<T>(_ result: CeremonyResult, _ ceremony: any PasskeyCeremony,
                                  _ call: () async throws -> T) async throws -> T {
        do {
            let value = try await call()
            ceremony.settle(result, accepted: true)
            return value
        } catch let error as HubError {
            if isRefusal(error) { ceremony.settle(result, accepted: false) }
            throw error
        }
    }

    /// The hub answered and did not take the credential: a 4xx. Connectivity, a 5xx and a malformed answer are not
    /// refusals: the hub may have taken it.
    static func isRefusal(_ error: HubError) -> Bool {
        guard let status = error.status else { return false }
        return (400..<500).contains(status)
    }
}
