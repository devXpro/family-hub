import CryptoKit
import Foundation

/// App Attest at the app-connect exchange (APPATTEST.md): the app proves to the hub that it is a genuine copy of an
/// allowed app, so that a hostile app on the same phone cannot exchange a code it was never meant to hold.
///
/// The steps, as the app runs them, once the sheet's callback has given the code and only when discovery says
/// `gatekeeper.app_attest`:
/// 1. `AppAttest.clientDataHash(publicURL:code:verifier:)`: what the attestation is bound to.
/// 2. `AppAttester.generateKey()` and `attestKey(_:clientDataHash:)`: a new key for this attempt, attested by Apple.
/// 3. `AppAttestation(keyID:object:)`, sent with `HubAPI.exchangeAppConnect(code:verifier:attestation:)`.
public enum AppAttest {
    /// The context line of the bound data. The hub (the gatekeeper) builds the same bytes.
    public static let context = "mcp-gatekeeper-app-connect-v1"

    /// The bytes the attestation is bound to: UTF-8 of `context \n public_url \n code \n verifier`.
    ///
    /// - Parameters:
    ///   - publicURL: the hub's origin as discovery's `gatekeeper.public_url` states it.
    ///   - code: the exchange's one-time code.
    ///   - verifier: the exchange's PKCE verifier.
    public static func clientData(publicURL: String, code: String, verifier: String) -> Data {
        Data("\(context)\n\(publicURL)\n\(code)\n\(verifier)".utf8)
    }

    /// `SHA-256(clientData)`: what `attestKey(_:clientDataHash:)` takes.
    public static func clientDataHash(publicURL: String, code: String, verifier: String) -> Data {
        Data(SHA256.hash(data: clientData(publicURL: publicURL, code: code, verifier: verifier)))
    }
}

/// Why the app could not be attested.
public enum AppAttestError: Error, Equatable, Sendable {
    /// This device cannot attest (`AppAttester.isSupported` is false): a simulator, or an unsupported device.
    case unsupported
    /// Apple's service failed (no network to it, a server error, a refused key): trying again may work.
    case failed
}

/// What proves the app: a fresh key and Apple's attestation of it, as the exchange sends them.
public struct AppAttestation: Sendable, Hashable {
    /// The key's id as Apple hands it over (base64 of 32 bytes).
    public let keyID: String
    /// The CBOR attestation object.
    public let object: Data

    /// - Returns: nil when `keyID` is not base64 of exactly 32 bytes.
    public init?(keyID: String, object: Data) {
        guard let bytes = Data(base64Encoded: keyID), bytes.count == 32 else { return nil }
        self.keyID = keyID
        self.object = object
    }

    /// `key_id` as the exchange body writes it: base64url of the key id's 32 bytes, without padding.
    public var wireKeyID: String {
        // The initializer checked the bytes, so the conversion cannot fail.
        WebAuthnWire.base64URL(Data(base64Encoded: keyID) ?? Data())
    }

    /// `attestation` as the exchange body writes it: base64url of the attestation object, without padding.
    public var wireObject: String {
        WebAuthnWire.base64URL(object)
    }
}

/// Apple's App Attest service as the app uses it. `LiveAppAttester` is the real one; `FakeAppAttester` serves tests,
/// previews and the fake hub (only a real iPhone can produce a real attestation).
public protocol AppAttester: Sendable {
    /// Whether this device can attest.
    var isSupported: Bool { get }
    /// A new key in the Secure Enclave: its id, base64 of 32 bytes.
    func generateKey() async throws -> String
    /// Apple's attestation object (CBOR) of the key, bound to `clientDataHash` (32 bytes).
    func attestKey(_ keyID: String, clientDataHash: Data) async throws -> Data
}

extension AppAttester {
    /// A new key attested for one exchange: the whole of steps 1 and 2.
    /// - Throws: `AppAttestError`.
    public func attest(publicURL: String, code: String, verifier: String) async throws(AppAttestError) -> AppAttestation {
        guard isSupported else { throw .unsupported }
        let hash = AppAttest.clientDataHash(publicURL: publicURL, code: code, verifier: verifier)
        do {
            let keyID = try await generateKey()
            let object = try await attestKey(keyID, clientDataHash: hash)
            guard let attestation = AppAttestation(keyID: keyID, object: object) else { throw AppAttestError.failed }
            return attestation
        } catch let error as AppAttestError {
            throw error
        } catch {
            throw .failed
        }
    }
}
