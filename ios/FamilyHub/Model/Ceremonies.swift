import AuthenticationServices
import Foundation
import HubKit
import UIKit

/// A ceremony's credential, and the app key behind it (the app-authenticator path only).
struct CeremonyResult: Sendable {
    /// The JSON to send as `credential` to the matching finish.
    let credential: Data
    /// The app's key that made or signed it; nil on the platform path.
    let appKey: AppKey?
}

/// Asks which person signs in when the app holds keys of several people for one hub; nil = cancelled.
typealias AccountChooser = @MainActor ([AppKey]) async -> AppKey?

/// The Face ID step of either sign-in path (IA O8), behind one interface so the sign-in glue is tested with fakes.
@MainActor
protocol PasskeyCeremony: AnyObject {
    /// Answers a registration's options (`register/begin`, `me/passkeys/begin`).
    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult
    /// Answers an assertion's options (`login/begin`, `stepup/begin`).
    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult
    /// Reports the finish's outcome for the key behind `result`: `accepted` keeps a pending key and drops the
    /// person's older ones; a refusal deletes a pending key. A key that is not pending is left as it is.
    func settle(_ result: CeremonyResult, accepted: Bool)
}

/// The app as its own authenticator (`AppAuthenticator`), for a hub that is not on a built-in domain.
@MainActor
final class AppKeyCeremony: PasskeyCeremony {
    let authenticator: AppAuthenticator
    private let chooser: AccountChooser

    init(authenticator: AppAuthenticator, chooser: @escaping AccountChooser) {
        self.authenticator = authenticator
        self.chooser = chooser
    }

    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        let registration = try await authenticator.register(options: options, reason: reason)
        return CeremonyResult(credential: registration.credential, appKey: registration.key)
    }

    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        do throws(PasskeyError) {
            let assertion = try await authenticator.assert(options: options, reason: reason)
            return CeremonyResult(credential: assertion.credential, appKey: assertion.key)
        } catch .accountChoiceRequired {
            // Keys of several people for this hub: the person picks one, before Face ID.
            let candidates = try authenticator.signInCandidates(options: options)
            guard let key = await chooser(candidates) else { throw .cancelled }
            let assertion = try await authenticator.assert(options: options, key: key, reason: reason)
            return CeremonyResult(credential: assertion.credential, appKey: assertion.key)
        }
    }

    func settle(_ result: CeremonyResult, accepted: Bool) {
        guard let key = result.appKey, key.isPending else { return }
        if accepted {
            try? authenticator.commit(key)
        } else {
            try? authenticator.discard(key)
        }
    }
}

/// Apple's passkeys from the Passwords app, for a hub on a built-in domain: the system sheet and Face ID.
@MainActor
final class PlatformCeremony: PasskeyCeremony {
    private let passkeys: PlatformPasskeys

    init(relyingParty: BuiltInRelyingParty) {
        passkeys = PlatformPasskeys(relyingParty)
    }

    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        CeremonyResult(credential: try await passkeys.register(options: options, anchor: try Self.anchor()),
                       appKey: nil)
    }

    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        CeremonyResult(credential: try await passkeys.assert(options: options, anchor: try Self.anchor()),
                       appKey: nil)
    }

    func settle(_ result: CeremonyResult, accepted: Bool) {}

    /// The key window the system sheet is shown over.
    private static func anchor() throws(PasskeyError) -> ASPresentationAnchor {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let windows = scenes.flatMap(\.windows)
        guard let window = windows.first(where: \.isKeyWindow) ?? windows.first else {
            throw .userVerificationUnavailable
        }
        return window
    }
}

#if DEBUG
/// A ceremony that answers at once with an empty credential (FakeHub takes any), or fails as told: the `-fakeHub`
/// launch, previews and tests.
@MainActor
final class FakeCeremony: PasskeyCeremony {
    /// The error the next ceremonies throw, if any.
    var failure: PasskeyError?
    /// How many ceremonies ran (registrations and assertions).
    private(set) var count = 0
    /// The reasons shown, in order.
    private(set) var reasons: [String] = []

    init(failure: PasskeyError? = nil) {
        self.failure = failure
    }

    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        try answer(reason)
    }

    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        try answer(reason)
    }

    func settle(_ result: CeremonyResult, accepted: Bool) {}

    private func answer(_ reason: String) throws(PasskeyError) -> CeremonyResult {
        count += 1
        reasons.append(reason)
        if let failure { throw failure }
        return CeremonyResult(credential: Data("{}".utf8), appKey: nil)
    }
}
#endif
