import CryptoKit
import Foundation

/// The bytes the gatekeeper's `docs/NATIVE.md` pins for a passkey ceremony ("The app authenticator"): base64url, the
/// server's options, `clientDataJSON`, `authenticatorData`, the COSE key, the attestation object and the credential
/// JSON. Both sign-in paths send credential JSON built here.
enum WebAuthnWire {
    // MARK: base64url (RFC 4648 §5, no padding)

    static func base64URL(_ data: Data) -> String {
        var text = data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
        while text.last == "=" { text.removeLast() }
        return text
    }

    /// Strict decoding: the base64url alphabet only, no padding, and the canonical spelling (unused trailing bits
    /// zero), so encoding the result again gives back the same text.
    static func decodeBase64URL(_ text: String) -> Data? {
        let bytes = Array(text.utf8)
        guard bytes.allSatisfy(LinkASCII.isBase64URL), bytes.count % 4 != 1 else { return nil }
        let standard = bytes.map { byte -> UInt8 in
            switch byte {
            case UInt8(ascii: "-"): UInt8(ascii: "+")
            case UInt8(ascii: "_"): UInt8(ascii: "/")
            default: byte
            }
        }
        let padding = String(repeating: "=", count: (4 - bytes.count % 4) % 4)
        guard let data = Data(base64Encoded: String(decoding: standard, as: UTF8.self) + padding),
              base64URL(data) == text
        else { return nil }
        return data
    }

    // MARK: The server's options

    /// A ceremony's challenge: the options' base64url text, kept verbatim for `clientDataJSON`, and its bytes for the
    /// platform API. At least 16 bytes (go-webauthn's minimum); base64url characters only, so it needs no JSON
    /// escaping.
    struct Challenge: Equatable, Sendable {
        let text: String
        let bytes: Data

        init?(_ text: String) {
            guard let bytes = WebAuthnWire.decodeBase64URL(text), bytes.count >= 16 else { return nil }
            self.text = text
            self.bytes = bytes
        }
    }

    /// What a registration takes from `PublicKeyCredentialCreationOptionsJSON` (`register/begin`,
    /// `me/passkeys/begin`).
    struct CreationRequest: Sendable {
        let userID: Data
        let userName: String
        let userDisplayName: String
        let challenge: Challenge
        let excludedCredentialIDs: [Data]
    }

    /// What an assertion takes from `PublicKeyCredentialRequestOptionsJSON` (`login/begin`, `stepup/begin`).
    struct AssertionRequest: Sendable {
        let challenge: Challenge
        /// Empty: a discoverable sign-in.
        let allowedCredentialIDs: [Data]
    }

    /// Reads creation options. Refuses `rp.id` other than `rpID` (absent included), no ES256 (`-7`) in
    /// `pubKeyCredParams`, and malformed members.
    static func creationRequest(_ options: WebAuthnOptions, rpID: String) throws(PasskeyError) -> CreationRequest {
        let decoded: CreationOptionsJSON
        do {
            decoded = try JSONDecoder().decode(CreationOptionsJSON.self, from: options.json)
        } catch {
            throw .invalidOptions
        }
        guard decoded.rp.id == rpID else { throw .wrongRelyingParty }
        guard (decoded.pubKeyCredParams ?? []).contains(where: { $0.type == "public-key" && $0.alg == -7 }) else {
            throw .unsupportedAlgorithm
        }
        guard let userID = decodeBase64URL(decoded.user.id), (1...64).contains(userID.count),
              let challenge = Challenge(decoded.challenge)
        else { throw .invalidOptions }
        let name = decoded.user.name ?? ""
        return CreationRequest(userID: userID, userName: name, userDisplayName: decoded.user.displayName ?? name,
                               challenge: challenge,
                               excludedCredentialIDs: try credentialIDs(decoded.excludeCredentials))
    }

    /// Reads request options. Refuses an `rpId` other than `rpID` (an absent one means `rpID`) and malformed
    /// members.
    static func assertionRequest(_ options: WebAuthnOptions, rpID: String) throws(PasskeyError) -> AssertionRequest {
        let decoded: RequestOptionsJSON
        do {
            decoded = try JSONDecoder().decode(RequestOptionsJSON.self, from: options.json)
        } catch {
            throw .invalidOptions
        }
        guard (decoded.rpId ?? rpID) == rpID else { throw .wrongRelyingParty }
        guard let challenge = Challenge(decoded.challenge) else { throw .invalidOptions }
        return AssertionRequest(challenge: challenge,
                                allowedCredentialIDs: try credentialIDs(decoded.allowCredentials))
    }

    /// The ids of the `public-key` descriptors (others are ignored, as WebAuthn says).
    private static func credentialIDs(_ descriptors: [DescriptorJSON]?) throws(PasskeyError) -> [Data] {
        var ids: [Data] = []
        for descriptor in descriptors ?? [] where descriptor.type == "public-key" {
            guard let id = decodeBase64URL(descriptor.id), !id.isEmpty else { throw .invalidOptions }
            ids.append(id)
        }
        return ids
    }

    private struct CreationOptionsJSON: Decodable {
        struct RP: Decodable {
            let id: String?
        }

        struct User: Decodable {
            let id: String
            let name: String?
            let displayName: String?
        }

        struct Parameter: Decodable {
            let type: String?
            let alg: Int?
        }

        let rp: RP
        let user: User
        let challenge: String
        let pubKeyCredParams: [Parameter]?
        let excludeCredentials: [DescriptorJSON]?
    }

    private struct RequestOptionsJSON: Decodable {
        let challenge: String
        let rpId: String?
        let allowCredentials: [DescriptorJSON]?
    }

    private struct DescriptorJSON: Decodable {
        let type: String?
        let id: String
    }

    // MARK: clientDataJSON

    enum CeremonyType: String {
        case create = "webauthn.create"
        case get = "webauthn.get"
    }

    /// `clientDataJSON`: exactly these members, in this order, no white space, no other member. The challenge
    /// (base64url) and the relying party's origin (`https://` and a DNS name, an optional port) need no JSON escaping.
    static func clientDataJSON(_ type: CeremonyType, challenge: Challenge,
                               relyingParty: AppAuthenticator.RelyingParty) -> Data {
        var json = #"{"type":""# + type.rawValue
        json += #"","challenge":""# + challenge.text
        json += #"","origin":""# + relyingParty.origin.string
        json += #"","crossOrigin":false}"#
        return Data(json.utf8)
    }

    // MARK: authenticatorData

    /// UP (`0x01`), UV (`0x04`), AT (`0x40`); BE (`0x08`), BS (`0x10`) and ED (`0x80`) are 0.
    static let registrationFlags: UInt8 = 0x45
    /// UP (`0x01`), UV (`0x04`); BE = BS = 0.
    static let assertionFlags: UInt8 = 0x05

    static func rpIDHash(_ rpID: String) -> Data {
        Data(SHA256.hash(data: Data(rpID.utf8)))
    }

    /// The credential id: `SHA-256(0x04 || X || Y)` of the uncompressed public key, 32 bytes.
    static func credentialID(of publicKey: P256.Signing.PublicKey) -> Data {
        Data(SHA256.hash(data: publicKey.x963Representation))
    }

    /// The COSE_Key (EC2, P-256, ES256) in CTAP2 canonical order: 77 bytes.
    static func coseKey(_ publicKey: P256.Signing.PublicKey) -> Data {
        let point = publicKey.rawRepresentation // X || Y, each 32 bytes, big-endian, left-padded with zeros
        var key = Data([0xA5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20])
        key.append(point.prefix(32))
        key.append(contentsOf: [0x22, 0x58, 0x20])
        key.append(point.suffix(32))
        return key
    }

    /// The AAGUID's 16 bytes, in the order of its text form.
    static func aaguidBytes(_ aaguid: UUID) -> Data {
        withUnsafeBytes(of: aaguid.uuid) { Data($0) }
    }

    /// A registration's `authenticatorData`, 164 bytes: `SHA-256(rp id)` · flags `0x45` · sign count 0 · AAGUID ·
    /// credential id length `00 20` · credential id · COSE_Key.
    static func registrationAuthenticatorData(rpID: String, aaguid: UUID, publicKey: P256.Signing.PublicKey) -> Data {
        var data = rpIDHash(rpID)
        data.append(registrationFlags)
        data.append(contentsOf: [0, 0, 0, 0])
        data.append(aaguidBytes(aaguid))
        data.append(contentsOf: [0x00, 0x20])
        data.append(credentialID(of: publicKey))
        data.append(coseKey(publicKey))
        return data
    }

    /// An assertion's `authenticatorData`, 37 bytes: `SHA-256(rp id)` · flags `0x05` · sign count 0.
    static func assertionAuthenticatorData(rpID: String) -> Data {
        var data = rpIDHash(rpID)
        data.append(assertionFlags)
        data.append(contentsOf: [0, 0, 0, 0])
        return data
    }

    // MARK: attestationObject

    /// `{"fmt": "none", "attStmt": {}, "authData": <authenticatorData>}`, CBOR, keys in CTAP2 canonical order: 194
    /// bytes for a registration's 164-byte `authenticatorData`.
    static func attestationObject(authenticatorData: Data) -> Data {
        var object = Data([0xA3])
        object.append(cborText("fmt"))
        object.append(cborText("none"))
        object.append(cborText("attStmt"))
        object.append(0xA0)
        object.append(cborText("authData"))
        object.append(cborByteStringHeader(authenticatorData.count))
        object.append(authenticatorData)
        return object
    }

    /// A short CBOR text string (fewer than 24 bytes).
    private static func cborText(_ text: String) -> Data {
        let bytes = Data(text.utf8)
        precondition(bytes.count < 24, "a short CBOR text")
        return Data([0x60 | UInt8(bytes.count)]) + bytes
    }

    /// The head of a CBOR byte string of `count` bytes (below 65536).
    private static func cborByteStringHeader(_ count: Int) -> Data {
        switch count {
        case ..<24: Data([0x40 | UInt8(count)])
        case ..<256: Data([0x58, UInt8(count)])
        default: Data([0x59, UInt8(count >> 8), UInt8(count & 0xFF)])
        }
    }

    // MARK: The signature

    /// What an assertion signs: `authenticatorData || SHA-256(clientDataJSON)`. ECDSA with SHA-256 hashes it once.
    static func signedData(authenticatorData: Data, clientDataJSON: Data) -> Data {
        authenticatorData + Data(SHA256.hash(data: clientDataJSON))
    }

    // MARK: The credential JSON

    /// The registration credential sent as `credential` to a registration finish.
    static func registrationCredential(credentialID: Data, clientDataJSON: Data, attestationObject: Data) -> Data {
        let id = base64URL(credentialID)
        return encode(RegistrationCredentialJSON(
            id: id, rawId: id,
            response: .init(clientDataJSON: base64URL(clientDataJSON),
                            attestationObject: base64URL(attestationObject))))
    }

    /// The assertion credential sent as `credential` to `login/finish` or `stepup/finish`. Without a user handle
    /// `userHandle` is left out.
    static func assertionCredential(credentialID: Data, clientDataJSON: Data, authenticatorData: Data, signature: Data,
                                    userHandle: Data?) -> Data {
        let id = base64URL(credentialID)
        return encode(AssertionCredentialJSON(
            id: id, rawId: id,
            response: .init(clientDataJSON: base64URL(clientDataJSON),
                             authenticatorData: base64URL(authenticatorData),
                             signature: base64URL(signature),
                             userHandle: userHandle.map(base64URL))))
    }

    private struct EmptyObject: Encodable {}

    private struct RegistrationCredentialJSON: Encodable {
        struct Response: Encodable {
            let clientDataJSON: String
            let attestationObject: String
            let transports = ["internal"]
        }

        let id: String
        let rawId: String
        let type = "public-key"
        let authenticatorAttachment = "platform"
        let clientExtensionResults = EmptyObject()
        let response: Response
    }

    private struct AssertionCredentialJSON: Encodable {
        struct Response: Encodable {
            let clientDataJSON: String
            let authenticatorData: String
            let signature: String
            let userHandle: String?
        }

        let id: String
        let rawId: String
        let type = "public-key"
        let authenticatorAttachment = "platform"
        let clientExtensionResults = EmptyObject()
        let response: Response
    }

    private static func encode(_ value: some Encodable) -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        do {
            return try encoder.encode(value)
        } catch {
            preconditionFailure("a credential of strings always encodes: \(error)")
        }
    }
}
