import AuthenticationServices
import Foundation

/// Apple's passkeys, from the Passwords app, for the hub at a built-in domain's own origin (Associated Domains
/// `webcredentials:`; `docs/NATIVE.md`, "Domains built into the app"). It can be made only from the pair
/// `SignInPath` checked (`BuiltInRelyingParty`), never from an RP ID a hub declared. The system shows its own sheet and
/// Face ID. The credential JSON is the app authenticator's, built from the platform's raw fields, with
/// `authenticatorAttachment: "platform"`; it goes to the same finishes.
@MainActor
public final class PlatformPasskeys {
    /// The hub's RP ID: a built-in domain, the host of `origin`.
    public let rpID: String
    /// The hub's origin: `https://<rpID>`.
    public let origin: HubOrigin

    /// - Parameter relyingParty: from `SignInPath.platformPasskeys`.
    public init(_ relyingParty: BuiltInRelyingParty) {
        self.rpID = relyingParty.rpID
        self.origin = relyingParty.origin
    }

    /// A new passkey for the person the options name: joining through an invite, a device link or a recovery link,
    /// or adding a passkey while signed in.
    ///
    /// - Parameters:
    ///   - options: the `options` of `register/begin` or `me/passkeys/begin`, as the server sent them.
    ///   - anchor: the window the system sheet is shown over.
    /// - Returns: the JSON to send as `credential` to the finish.
    public func register(options: WebAuthnOptions, anchor: ASPresentationAnchor) async throws(PasskeyError) -> Data {
        let request = try WebAuthnWire.creationRequest(options, rpID: rpID)
        let provider = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: rpID)
        let registration = provider.createCredentialRegistrationRequest(
            challenge: request.challenge.bytes, name: request.userName, userID: request.userID)
        registration.displayName = request.userDisplayName.isEmpty ? nil : request.userDisplayName
        registration.userVerificationPreference = .required
        registration.attestationPreference = .none
        registration.excludedCredentials = request.excludedCredentialIDs.map {
            ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0)
        }
        switch await perform(registration, anchor: anchor) {
        case .registration(let fields): return try Self.registrationCredential(fields)
        case .failure(let error): throw error
        case .assertion: throw .unexpectedResponse
        }
    }

    /// Signs in with a passkey of the hub: discoverable when the options have no `allowCredentials` (`login/begin`),
    /// only a listed passkey when they do (`stepup/begin`).
    ///
    /// - Parameters:
    ///   - options: the `options` of `login/begin` or `stepup/begin`, as the server sent them.
    ///   - anchor: the window the system sheet is shown over.
    /// - Returns: the JSON to send as `credential` to the finish.
    public func assert(options: WebAuthnOptions, anchor: ASPresentationAnchor) async throws(PasskeyError) -> Data {
        let request = try WebAuthnWire.assertionRequest(options, rpID: rpID)
        let provider = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: rpID)
        let assertion = provider.createCredentialAssertionRequest(challenge: request.challenge.bytes)
        assertion.userVerificationPreference = .required
        assertion.allowedCredentials = request.allowedCredentialIDs.map {
            ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0)
        }
        switch await perform(assertion, anchor: anchor) {
        case .assertion(let fields): return try Self.assertionCredential(fields)
        case .failure(let error): throw error
        case .registration: throw .unexpectedResponse
        }
    }

    private func perform(_ request: ASAuthorizationRequest, anchor: ASPresentationAnchor) async -> PlatformOutcome {
        let controller = ASAuthorizationController(authorizationRequests: [request])
        let delegate = PlatformControllerDelegate(anchor: anchor)
        controller.delegate = delegate
        controller.presentationContextProvider = delegate
        let outcome = await withCheckedContinuation { continuation in
            delegate.continuation = continuation
            controller.performRequests()
        }
        withExtendedLifetime(delegate) {} // the controller holds its delegate weakly
        return outcome
    }

    // MARK: The credential JSON from the platform's raw fields

    /// The registration credential: `id` and `rawId` from `credentialID`, `clientDataJSON` and `attestationObject`
    /// from the raw fields, `transports: ["internal"]`.
    nonisolated static func registrationCredential(_ fields: PlatformRegistration) throws(PasskeyError) -> Data {
        guard !fields.credentialID.isEmpty, !fields.rawClientDataJSON.isEmpty,
              let attestationObject = fields.rawAttestationObject, !attestationObject.isEmpty
        else { throw .unexpectedResponse }
        return WebAuthnWire.registrationCredential(credentialID: fields.credentialID,
                                                   clientDataJSON: fields.rawClientDataJSON,
                                                   attestationObject: attestationObject)
    }

    /// The assertion credential: `id` and `rawId` from `credentialID`, then `clientDataJSON`, `authenticatorData`,
    /// `signature` and `userHandle` (from `userID`; left out when empty) from the raw fields.
    nonisolated static func assertionCredential(_ fields: PlatformAssertion) throws(PasskeyError) -> Data {
        guard !fields.credentialID.isEmpty, !fields.rawClientDataJSON.isEmpty, !fields.rawAuthenticatorData.isEmpty,
              !fields.signature.isEmpty
        else { throw .unexpectedResponse }
        return WebAuthnWire.assertionCredential(credentialID: fields.credentialID,
                                                clientDataJSON: fields.rawClientDataJSON,
                                                authenticatorData: fields.rawAuthenticatorData,
                                                signature: fields.signature,
                                                userHandle: fields.userID.isEmpty ? nil : fields.userID)
    }

    /// The error a failed request gives.
    nonisolated static func passkeyError(_ error: any Error) -> PasskeyError {
        guard let error = error as? ASAuthorizationError else {
            return .platformFailed(code: (error as NSError).code)
        }
        switch error.code {
        case .canceled: return .cancelled
        case .matchedExcludedCredential: return .alreadyRegistered
        case .deviceNotConfiguredForPasskeyCreation: return .userVerificationUnavailable
        default: return .platformFailed(code: error.code.rawValue)
        }
    }
}

/// The raw fields of a platform registration (`ASAuthorizationPlatformPublicKeyCredentialRegistration`).
struct PlatformRegistration: Sendable {
    let credentialID: Data
    let rawClientDataJSON: Data
    let rawAttestationObject: Data?
}

/// The raw fields of a platform assertion (`ASAuthorizationPlatformPublicKeyCredentialAssertion`).
struct PlatformAssertion: Sendable {
    let credentialID: Data
    let rawClientDataJSON: Data
    let rawAuthenticatorData: Data
    let signature: Data
    let userID: Data
}

enum PlatformOutcome: Sendable {
    case registration(PlatformRegistration)
    case assertion(PlatformAssertion)
    case failure(PasskeyError)
}

/// Turns the controller's delegate calls into one outcome. Lives until the request ends.
@MainActor
private final class PlatformControllerDelegate: NSObject, ASAuthorizationControllerDelegate,
    ASAuthorizationControllerPresentationContextProviding {
    let anchor: ASPresentationAnchor
    var continuation: CheckedContinuation<PlatformOutcome, Never>?

    init(anchor: ASPresentationAnchor) {
        self.anchor = anchor
    }

    func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
        anchor
    }

    func authorizationController(controller: ASAuthorizationController,
                                 didCompleteWithAuthorization authorization: ASAuthorization) {
        switch authorization.credential {
        case let registration as ASAuthorizationPlatformPublicKeyCredentialRegistration:
            finish(.registration(PlatformRegistration(credentialID: registration.credentialID,
                                                      rawClientDataJSON: registration.rawClientDataJSON,
                                                      rawAttestationObject: registration.rawAttestationObject)))
        case let assertion as ASAuthorizationPlatformPublicKeyCredentialAssertion:
            finish(.assertion(PlatformAssertion(credentialID: assertion.credentialID,
                                                rawClientDataJSON: assertion.rawClientDataJSON,
                                                rawAuthenticatorData: assertion.rawAuthenticatorData,
                                                signature: assertion.signature, userID: assertion.userID)))
        default:
            finish(.failure(.unexpectedResponse))
        }
    }

    func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: any Error) {
        finish(.failure(PlatformPasskeys.passkeyError(error)))
    }

    private func finish(_ outcome: PlatformOutcome) {
        continuation?.resume(returning: outcome)
        continuation = nil
    }
}
