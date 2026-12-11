import Foundation
import Security

// Sealed setup fields (contract.FieldSealed, docs/CONTRACT.md): the app encrypts a setup value to the public key the
// module publishes in SetupState.key, so the hub, the tunnel and every log only ever carry ciphertext. The checks and
// the bytes are those of pkg/contract/sealed and web/src/lib/sealed.ts: RSA-OAEP with SHA-256 and MGF1-SHA-256 under a
// label that binds the value to one module, account, person, field and key, sent as
// sealed.v1.<kid>.<base64url of the ciphertext, without padding>.
//
// Apple's frameworks have no RSA-OAEP that takes a label (CryptoKit has no RSA, and Security.framework's
// rsaEncryptionOAEPSHA256 always uses an empty one), so the EME-OAEP encoding is written out here (OAEP.swift) and
// only the RSA primitive comes from Security.framework, as raw RSA. HubKit never decrypts.

/// contract.SealKey: a module's public key for sealed fields, RSA 3072 (e = 65537) as standard base64 of the DER SPKI.
public struct SealKey: Codable, Hashable, Sendable {
    /// 1-64 characters of [A-Za-z0-9_-].
    public var kid: String
    /// "RSA-OAEP-256".
    public var alg: String
    /// Standard base64, padded, of the DER SubjectPublicKeyInfo.
    public var spki: String

    public init(kid: String, alg: String, spki: String) {
        self.kid = kid
        self.alg = alg
        self.spki = spki
    }
}

/// SealTarget is what a value is sealed for; account and person are the ids of the identity the hub signs (acc, sub).
/// `form` is nil for a setup field, and the id of the form for a field of a module's form, which has its own label.
public struct SealTarget: Hashable, Sendable {
    public var module: String
    public var account: String
    public var person: String
    public var field: String
    public var form: String?

    public init(module: String, account: String, person: String, field: String, form: String? = nil) {
        self.module = module
        self.account = account
        self.person = person
        self.field = field
        self.form = form
    }
}

/// SealError: the key is not one to encrypt to (`key`: send nothing), or the value is too long for it. The raw values
/// are the web's SealError reasons.
public enum SealError: String, Error, Sendable {
    case key
    case tooLong = "too_long"
}

/// Sealed seals setup values for the module that asks for them (sealed fields).
public enum Sealed {
    /// SealKey.alg of every key the app seals to.
    public static let alg = "RSA-OAEP-256"

    /// The longest value, in UTF-8 bytes, RSA-OAEP with SHA-256 encrypts under a 3072-bit key: 384 − 2·32 − 2 = 318.
    public static let maxSealedBytes = modulusBytes - 2 * OAEP.hashLength - 2

    static let bits = 3072
    static let modulusBytes = bits / 8
    static let prefix = "sealed.v1."

    /// label is pkg/contract/sealed.Label for a setup field, fh-sealed/v1|<module>|<account>|<person>|<field>|<kid>,
    /// and sealed.FormLabel for a form's field, fh-sealed-form/v1|<module>|<account>|<person>|<form>|<field>|<kid>: a
    /// value sealed for one never opens as the other, nor for another form or field.
    public static func label(for target: SealTarget, kid: String) -> String {
        if let form = target.form {
            return "fh-sealed-form/v1|\(target.module)|\(target.account)|\(target.person)|\(form)|\(target.field)|\(kid)"
        }
        return "fh-sealed/v1|\(target.module)|\(target.account)|\(target.person)|\(target.field)|\(kid)"
    }

    /// sealedBytes is the length of value in UTF-8, the measure of maxSealedBytes.
    public static func sealedBytes(_ value: String) -> Int {
        value.utf8.count
    }

    /// seal encrypts value to the module's key for target and gives the sealed form, the only one the hub passes on.
    /// A value over maxSealedBytes is `tooLong`; a missing key, or one the app must not encrypt to, is `key`, and so is
    /// a failure of the system's cryptography: nothing is sealed then.
    public static func seal(_ value: String, to key: SealKey?, for target: SealTarget) throws(SealError) -> String {
        var seed = [UInt8](repeating: 0, count: OAEP.hashLength)
        defer { wipe(&seed) }
        guard SecRandomCopyBytes(kSecRandomDefault, seed.count, &seed) == errSecSuccess else { throw .key }
        return try seal(value, to: key, for: target, seed: seed)
    }

    /// seal with the OAEP seed given instead of a random one. Internal: only the known-answer test calls it, since a
    /// seed that is not fresh and random breaks the encryption.
    static func seal(
        _ value: String, to key: SealKey?, for target: SealTarget, seed: [UInt8]
    ) throws(SealError) -> String {
        var plain = Array(value.utf8)
        defer { wipe(&plain) }
        guard plain.count <= maxSealedBytes else { throw .tooLong }
        let sealingKey = try importKey(key)
        let label = Array(label(for: target, kid: sealingKey.kid).utf8)
        let ciphertext = try encrypt(plain, label: label, seed: seed, key: sealingKey.secKey)
        return prefix + sealingKey.kid + "." + base64URL(ciphertext)
    }

    /// encrypt is RSAES-OAEP-ENCRYPT (RFC 8017 §7.1.1): the EME-OAEP encoding (OAEP.encode), then RSAEP, c = EM^e mod
    /// n, by Security.framework's raw RSA, as k = 384 bytes.
    static func encrypt(_ message: [UInt8], label: [UInt8], seed: [UInt8], key: SecKey) throws(SealError) -> [UInt8] {
        var em = OAEP.encode(message: message, label: label, seed: seed, k: modulusBytes)
        // EM unmasks to the plaintext without any key: Security reads it from a buffer of ours, wiped like the rest.
        let input = NSMutableData(bytes: em, length: em.count)
        defer {
            wipe(&em)
            _ = memset_s(input.mutableBytes, input.length, 0, input.length)
        }
        guard let ciphertext = SecKeyCreateEncryptedData(key, .rsaEncryptionRaw, input as CFData, nil) as Data?,
              ciphertext.count == modulusBytes
        else { throw .key }
        return [UInt8](ciphertext)
    }

    /// base64URL is base64url without padding (RFC 4648 §5), as Go's base64.RawURLEncoding writes it.
    static func base64URL(_ bytes: [UInt8]) -> String {
        Data(bytes).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

/// wipe overwrites bytes with zeros where they are (memset_s, which the optimiser keeps). The caller holds the only
/// reference to the buffer: wiping a shared one would copy it first and leave the original as it was.
func wipe(_ bytes: inout [UInt8]) {
    bytes.withUnsafeMutableBytes { buffer in
        guard let base = buffer.baseAddress else { return }
        _ = memset_s(base, buffer.count, 0, buffer.count)
    }
}
