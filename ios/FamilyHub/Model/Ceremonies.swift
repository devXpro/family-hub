import Foundation
import HubKit

/// A ceremony's credential, and the app key behind it (the app-authenticator path only).
struct CeremonyResult: Sendable {
    /// The JSON to send as `credential` to the matching finish.
    let credential: Data
    /// The app's key that made or signed it; nil from a fake ceremony.
    let appKey: AppKey?
}

/// Asks which person signs in when the app holds keys of several people for one hub; nil = cancelled.
typealias AccountChooser = @MainActor ([AppKey]) async -> AppKey?

/// The Face ID step (IA O8), behind one interface so the sign-in glue is tested with fakes.
@MainActor
protocol PasskeyCeremony: AnyObject {
    /// Answers a registration's options (`register/begin`, `me/passkeys/begin`), Face ID first. Every registration
    /// goes this way but the one app connect makes (`register(options:grant:)`).
    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult
    /// Answers the options of `register/begin` for the device link app connect made, with no prompt of its own. The
    /// `grant` is what the exchange answered: only HubKit can make one, so nothing else reaches this method.
    func register(options: WebAuthnOptions, grant: AppConnectToken) throws(PasskeyError) -> CeremonyResult
    /// Answers an assertion's options (`login/begin`, `stepup/begin`).
    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult
    /// Reports the finish's outcome for the key behind `result`: `accepted` keeps a pending key and drops the
    /// person's older ones; a refusal deletes a pending key. A key that is not pending is left as it is.
    func settle(_ result: CeremonyResult, accepted: Bool)
}

/// The app as its own authenticator (`AppAuthenticator`): every hub.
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

    func register(options: WebAuthnOptions, grant: AppConnectToken) throws(PasskeyError) -> CeremonyResult {
        let registration = try authenticator.register(options: options, grant: grant)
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
    /// The grants of the registrations that ran without a prompt (app connect's), in order.
    private(set) var grants: [AppConnectToken] = []

    init(failure: PasskeyError? = nil) {
        self.failure = failure
    }

    func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        try answer(reason)
    }

    func register(options: WebAuthnOptions, grant: AppConnectToken) throws(PasskeyError) -> CeremonyResult {
        grants.append(grant)
        return try answer(nil)
    }

    func assert(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> CeremonyResult {
        try answer(reason)
    }

    func settle(_ result: CeremonyResult, accepted: Bool) {}

    /// - Parameter reason: what Face ID would say; nil for a registration without a prompt.
    private func answer(_ reason: String?) throws(PasskeyError) -> CeremonyResult {
        count += 1
        if let reason { reasons.append(reason) }
        if let failure { throw failure }
        return CeremonyResult(credential: Data("{}".utf8), appKey: nil)
    }
}
#endif
