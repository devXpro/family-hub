import Foundation

/// Why a ceremony of the app authenticator (`AppAuthenticator`) gave no credential, or why one of its keys could not be
/// kept.
public enum PasskeyError: Error, Equatable, Sendable {
    /// The server's options are not WebAuthn options this client can use: not JSON, a missing member, a challenge
    /// shorter than 16 bytes or not canonical base64url, a user handle that is empty or longer than 64 bytes.
    case invalidOptions
    /// The hub's RP ID or origin (from discovery) is malformed: the origin is not a canonical `https://host[:port]`,
    /// the RP ID is not a lowercase DNS name, or the origin's host is neither the RP ID nor a subdomain of it.
    case invalidRelyingParty
    /// The options name an RP ID other than the hub's.
    case wrongRelyingParty
    /// `pubKeyCredParams` has no ES256 (`-7`).
    case unsupportedAlgorithm
    /// `excludeCredentials` lists a key this device holds for the hub: the device is already connected.
    case alreadyRegistered
    /// No key of this server: none for its RP ID, or none of them listed in `allowCredentials`. Nothing was signed.
    case noKeyForThisServer
    /// The only keys for the RP ID were made for another origin. Nothing was signed.
    case originMismatch
    /// Keys of several people can sign in: the caller asks which (`AppAuthenticator.signInCandidates`) and passes it.
    case accountChoiceRequired
    /// The key is not one this authenticator holds for its hub.
    case unknownKey
    /// Only a pending key can be discarded.
    case keyNotPending
    /// A stored private key is unreadable or does not belong to its credential id.
    case corruptKey
    /// The person cancelled Face ID or the passcode.
    case cancelled
    /// Face ID or the passcode failed.
    case userVerificationFailed
    /// The device cannot verify its owner (no passcode set) or is not set up for passkeys.
    case userVerificationUnavailable
    /// The Keychain refused (an `OSStatus`).
    case keychain(OSStatus)
}
