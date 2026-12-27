import CryptoKit
import Foundation

// The statements, hashes, bundles and envelopes of confirmations, as Go's pkg/contract/confirm makes them (its file
// for each is named in the comments). Nothing here holds a private key: what signs or opens comes in from the caller
// (`UnlockedDeviceKeys` on the phone, a software key in the tests).

/// What the phone and the hub sign, hash and check (Go's `confirm.go`, `request.go`).
public enum ConfirmCrypto {
    /// `KeysStatement`: what the device keys' proof signs.
    public static func keysStatement(hub: String, device: String, sign: Data, agree: Data) -> Data {
        ConfirmFormat.tuple([Data(ConfirmFormat.Label.deviceKeys.utf8), Data(hub.utf8), Data(device.utf8), sign, agree])
    }

    /// `ReceiverKeyStatement`: what a receiver's identity key signs to vouch for a short-lived key.
    public static func receiverKeyStatement(hub: String, module: String, receiver: String, key: Data, exp: Int64,
                                            nonce: String) -> Data {
        ConfirmFormat.tuple([Data(ConfirmFormat.Label.receiverKey.utf8), Data(hub.utf8), Data(module.utf8),
                             Data(receiver.utf8), key, Data(ConfirmFormat.number(exp).utf8), Data(nonce.utf8)])
    }

    /// `CheckReceiverKey`: both keys are P-256 points, the short-lived key is not expired at `now` and expires at
    /// most an hour after it, and the identity key signed it for this hub, module, receiver and nonce. Answers the
    /// identity key and the short-lived key (65 bytes each).
    public static func checkReceiverKey(hub: String, module: String, _ r: ConfirmReceiver,
                                        now: Date) throws(ConfirmFormatError) -> (identity: Data, key: Data) {
        let identity = try ConfirmFormat.decodeKey(r.identity)
        let key = try ConfirmFormat.decodeKey(r.key)
        let exp = Date(timeIntervalSince1970: TimeInterval(r.keyExp))
        guard exp > now, exp.timeIntervalSince(now) <= ConfirmFormat.maxReceiverKeyLife else { throw .key }
        guard let sig = ConfirmFormat.decode(r.keySig) else { throw .signature }
        try ConfirmFormat.verify(key: identity, message: receiverKeyStatement(
            hub: hub, module: module, receiver: r.id, key: key, exp: r.keyExp, nonce: r.keyNonce), signature: sig)
        return (identity, key)
    }

    /// `RequestTuple`: the hub, the module and every field of the item exactly as written (Go's `request.go`). An
    /// item with `trust` (which never has a bundle) adds, after the bundle's "0", "trust" and the trust's id, name and
    /// identity; an item with `mint` (never with a bundle or a trust) adds "mint" and the mint's fields (`mintFields`);
    /// an item with neither adds nothing.
    public static func requestTuple(hub: String, module: String, _ it: ConfirmItem) -> Data {
        var f = [ConfirmFormat.Label.request, hub, module, it.account, it.person, it.id, it.title,
                 ConfirmFormat.number(Int64(it.lines.count))]
        f += it.lines
        f += [it.code, it.requires, it.createdAt, it.expiresAt]
        guard let b = it.bundle else {
            f.append("0")
            if let t = it.trust { f += ["trust", t.id, t.name, t.identity] }
            if let m = it.mint { f += mintFields(m) }
            return ConfirmFormat.tuple(f)
        }
        f += ["1", b.form, b.value, ConfirmFormat.number(Int64(b.expect.count))]
        for k in ConfirmFormat.sortedKeys(b.expect) { f += [k, b.expect[k] ?? ""] }
        f += [b.context, ConfirmFormat.number(Int64(b.show))]
        if let r = b.receiver {
            f += ["1", r.id, r.name, r.identity, r.key, ConfirmFormat.number(r.keyExp), r.keyNonce, r.keySig]
        } else {
            f += ["0"]
        }
        return ConfirmFormat.tuple(f)
    }

    /// A mint's part of the request tuple: "mint", the form, the given values, the generate rules (each key with its
    /// length, symbols, min, max, max_consecutive and pattern, numbers in decimal), the bound texts (each map as its
    /// count, then its keys in byte order with their values), the context, then "0" or "1" and the receiver's fields.
    static func mintFields(_ m: ConfirmMint) -> [String] {
        var f = ["mint", m.form, ConfirmFormat.number(Int64(m.values.count))]
        for k in ConfirmFormat.sortedKeys(m.values) { f += [k, m.values[k] ?? ""] }
        f.append(ConfirmFormat.number(Int64(m.generate.count)))
        for k in m.generate.keys.sorted(by: { $0.utf8.lexicographicallyPrecedes($1.utf8) }) {
            guard let g = m.generate[k] else { continue }
            f += [k, ConfirmFormat.number(Int64(g.length)), g.symbols, ConfirmFormat.number(Int64(g.min)),
                  ConfirmFormat.number(Int64(g.max)), ConfirmFormat.number(Int64(g.maxConsecutive)), g.pattern]
        }
        f.append(ConfirmFormat.number(Int64(m.bound.count)))
        for k in ConfirmFormat.sortedKeys(m.bound) { f += [k, m.bound[k] ?? ""] }
        f.append(m.context)
        if let r = m.receiver {
            f += ["1", r.id, r.name, r.identity, r.key, ConfirmFormat.number(r.keyExp), r.keyNonce, r.keySig]
        } else {
            f.append("0")
        }
        return f
    }

    /// `RequestHash`: the SHA-256 of `requestTuple`, what the phone signs.
    public static func requestHash(hub: String, module: String, _ it: ConfirmItem) -> Data {
        Data(SHA256.hash(data: requestTuple(hub: hub, module: module, it)))
    }

    /// `Decision.Statement`: the request hash (32 bytes), the decision, its reason, the signing key's id, when (Unix
    /// milliseconds) and the SHA-256 of the envelope (an empty field without one). Every decision on an item with a
    /// mint (`mint`, whatever the decision) is v2: the same fields under `fh-confirm-decision/v2`, then the SHA-256 of
    /// the bundle (an empty field without one); any other is v1, as released apps sign it.
    public static func decisionStatement(request: Data, decision: ConfirmDecision, reason: String, deviceKey: String,
                                         decidedAt: Int64, envelope: String?, mint: Bool = false,
                                         bundle: String? = nil) -> Data {
        func digest(_ s: String?) -> Data { s.map { Data(SHA256.hash(data: Data($0.utf8))) } ?? Data() }
        var f = [Data((mint ? ConfirmFormat.Label.decisionV2 : ConfirmFormat.Label.decision).utf8), request,
                 Data(decision.rawValue.utf8), Data(reason.utf8), Data(deviceKey.utf8),
                 Data(ConfirmFormat.number(decidedAt).utf8), digest(envelope)]
        if mint { f.append(digest(bundle)) }
        return ConfirmFormat.tuple(f)
    }
}

/// A form submission's values sealed to the person's own phone (Go's `dsealed.go`): the fields with `seal: device`
/// that have a value, and the submission's text fields bound in, as one bundle sealed to the phone's own key
/// agreement key and signed with its own bundle key (`dsealed.v2.<kid>.<ciphertext>.<signature>`). The phone verifies
/// that signature with its own key before it opens a bundle, so a bundle sealed by anyone else from the public agree
/// key (a lying hub) is refused.
public struct DeviceBundle: Sendable, Hashable, Codable {
    public static let prefix = "dsealed.v2."
    public static let version = 1
    /// Bytes of the JSON before padding.
    public static let maxPlain = 2048
    /// The JSON is padded with zero bytes to a multiple of it.
    public static let padding = 256
    /// The longest bundle string.
    public static let maxLength = 3072

    public var v: Int
    /// Field key → value of the fields sealed to the device; at least one.
    public var values: [String: String]
    /// The submission's text fields, key → value (empty ones left out).
    public var bound: [String: String]

    enum CodingKeys: String, CodingKey { case v, values, bound }

    public init(values: [String: String], bound: [String: String] = [:]) {
        self.v = Self.version
        self.values = values
        self.bound = bound
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        v = try c.decode(Int.self, forKey: .v)
        values = try c.decodeIfPresent([String: String].self, forKey: .values) ?? [:]
        bound = try c.decodeIfPresent([String: String].self, forKey: .bound) ?? [:]
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(v, forKey: .v)
        try c.encode(values, forKey: .values)
        if !bound.isEmpty { try c.encode(bound, forKey: .bound) }
    }

    /// A form or field key: `^[a-z][a-z0-9_]{0,31}$`.
    static func isKey(_ s: String) -> Bool {
        let u = Array(s.utf8)
        guard (1...32).contains(u.count), (0x61...0x7a).contains(u[0]) else { return false }
        return u.allSatisfy { (0x61...0x7a).contains($0) || (0x30...0x39).contains($0) || $0 == 0x5f }
    }

    /// May be sealed: the version, at least one value, keys of a field's form, no NUL.
    var isValid: Bool {
        guard v == Self.version, !values.isEmpty else { return false }
        return [values, bound].allSatisfy { m in m.allSatisfy { Self.isKey($0.key) && !$0.value.utf8.contains(0) } }
    }

    /// `DeviceInfo`: the HPKE info, binding the hub, the module, the account, the person, the form and the key.
    public static func info(hub: String, module: String, account: String, person: String, form: String,
                            kid: String) -> Data {
        ConfirmFormat.tuple([ConfirmFormat.Label.deviceSeal, hub, module, account, person, form, kid])
    }

    /// `BundleStatement`: what the bundle's signature signs: the binding, the key id and the SHA-256 of the
    /// ciphertext, never a plaintext value.
    public static func statement(hub: String, module: String, account: String, person: String, form: String,
                                 kid: String, ciphertext: Data) -> Data {
        ConfirmFormat.tuple([Data(ConfirmFormat.Label.bundleSig.utf8), Data(hub.utf8), Data(module.utf8),
                             Data(account.utf8), Data(person.utf8), Data(form.utf8), Data(kid.utf8),
                             Data(SHA256.hash(data: ciphertext))])
    }

    /// `ParseBundle`: the key id, the ciphertext and the signature; checks the form and the sizes only (an unsigned
    /// bundle, or a signature that is not 64 bytes, is `format`).
    public static func parse(_ value: String) throws(ConfirmFormatError)
        -> (kid: String, ciphertext: Data, signature: Data) {
        guard value.utf8.count <= maxLength, let dot = value.lastIndex(of: "."),
              let sig = ConfirmFormat.decode(String(value[value.index(after: dot)...])),
              sig.count == ConfirmFormat.signatureLength
        else { throw .format }
        let (kid, ct) = try ConfirmFormat.cut(String(value[..<dot]), prefix: prefix, maxLength: maxLength)
        let body = ct.count - ConfirmFormat.encLength - ConfirmFormat.tagLength
        guard body >= padding, body % padding == 0, body <= maxPlain else { throw .format }
        return (kid, ct, sig)
    }

    /// `BundleKID`: the key id of the device key a bundle is sealed to, nil for no bundle.
    public static func kid(of value: String) -> String? { try? parse(value).kid }

    /// `SealBundle`: seals the bundle to the device's own key agreement key `agree` (65 bytes) for `form` of `person`
    /// in `account`, at `module` on `hub`, and signs it through `sign` (the device's own bundle key). The phone seals
    /// only to its own key, never to one it was sent.
    public func seal(to agree: Data, hub: String, module: String, account: String, person: String, form: String,
                     sign: (Data) throws -> Data) throws(ConfirmFormatError) -> String {
        guard isValid, Self.isKey(form) else { throw .format }
        var plain = try Self.json(self)
        defer { ConfirmFormat.wipe(&plain) }
        guard plain.count <= Self.maxPlain else { throw .tooLarge }
        let kid = ConfirmFormat.kid(agree)
        var padded = ConfirmFormat.pad(plain, block: Self.padding)
        defer { ConfirmFormat.wipe(&padded) }
        let ct = try ConfirmFormat.seal(to: agree, info: Self.info(hub: hub, module: module, account: account,
                                                                    person: person, form: form, kid: kid),
                                        plain: padded)
        let signature: Data
        do {
            signature = try sign(Self.statement(hub: hub, module: module, account: account, person: person,
                                                form: form, kid: kid, ciphertext: ct))
        } catch {
            throw .signature
        }
        return Self.prefix + kid + "." + ConfirmFormat.encode(ct) + "." + ConfirmFormat.encode(signature)
    }

    /// `VerifyBundle`: the bundle's signature verifies with the device's own bundle key `bundleKey` (65 bytes) for
    /// `form` of `person` in `account`, at `module` on `hub`. Not of a bundle's form is `format`; signed by another
    /// key, or for another binding, `signature`.
    public static func verify(_ value: String, bundleKey: Data, hub: String, module: String, account: String,
                              person: String, form: String) throws(ConfirmFormatError) {
        let (kid, ct, sig) = try parse(value)
        try ConfirmFormat.verify(key: bundleKey, message: statement(hub: hub, module: module, account: account,
                                                                    person: person, form: form, kid: kid,
                                                                    ciphertext: ct), signature: sig)
    }

    /// `OpenBundle`: verifies the signature with the device's own bundle key `bundleKey`, then opens `value` with the
    /// device's key agreement key (whose public part is `agree`) through `open` (the ciphertext and the info in, the
    /// padded plaintext out) for `form` of `person` in `account`, at `module` on `hub`. Another key is `unknownKey`, a
    /// bundle this device did not sign `signature`, any other binding `open`.
    public static func open(_ value: String, agree: Data, bundleKey: Data, hub: String, module: String,
                            account: String, person: String, form: String,
                            with open: (Data, Data) throws -> Data) throws(ConfirmFormatError) -> DeviceBundle {
        let (kid, ct, _) = try parse(value)
        guard kid == ConfirmFormat.kid(agree) else { throw .unknownKey }
        try verify(value, bundleKey: bundleKey, hub: hub, module: module, account: account, person: person,
                   form: form)
        let info = Self.info(hub: hub, module: module, account: account, person: person, form: form, kid: kid)
        var padded: Data
        do {
            padded = try open(ct, info)
        } catch {
            throw .open
        }
        defer { ConfirmFormat.wipe(&padded) }
        var plain = ConfirmFormat.unpad(padded)
        defer { ConfirmFormat.wipe(&plain) }
        guard let b = try? JSONDecoder().decode(DeviceBundle.self, from: plain), b.isValid else { throw .open }
        return b
    }

    /// `CheckExpect`: every expected value is the bound value of that key, exactly: compared as bytes, never as
    /// canonically equivalent text (Swift's `String ==`).
    public func holds(_ expect: [String: String]) -> Bool {
        expect.allSatisfy { key, value in bound[key].map { Self.sameBytes($0, value) } ?? false }
    }

    /// The two texts are the same UTF-8 bytes.
    public static func sameBytes(_ a: String, _ b: String) -> Bool { Array(a.utf8) == Array(b.utf8) }

    static func json<T: Encodable>(_ value: T) throws(ConfirmFormatError) -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(value) else { throw .format }
        return data
    }
}

/// What the phone hands a receiver after an approval (Go's `envelope.go`): the bundle's values with the module's
/// context, signed with the device signing key and sealed to the receiver's short-lived key.
public struct ConfirmEnvelope: Sendable, Hashable, Codable {
    public static let prefix = "fhenv.v1."
    public static let version = 1
    public static let padding = 256
    /// Bytes of the JSON before padding; above it the phone answers `failed`/`too_large`.
    public static let maxPlain = 4096
    /// The longest envelope string.
    public static let maxLength = 6144

    public var v: Int
    /// The module's item id of the confirmation.
    public var confirm: String
    /// The request hash, base64url.
    public var request: String
    public var context: String
    public var values: [String: String]
    public var bound: [String: String]
    /// Unix milliseconds of the phone's clock.
    public var approvedAt: Int64
    /// Set by the phone only on a mint's envelope, never on one opened from a stored bundle: signed, so a receiver
    /// tells fresh values from stored ones by it, never by the module's `context`.
    public var mint: Bool
    /// The device signing key, base64url of 65 bytes, and its signature over `statement`.
    public var devicePub: String
    public var sig: String

    enum CodingKeys: String, CodingKey {
        case v, confirm, request, context, values, bound, sig, mint
        case approvedAt = "approved_at"
        case devicePub = "device_pub"
    }

    public init(confirm: String, request: String, context: String, values: [String: String],
                bound: [String: String], approvedAt: Int64, mint: Bool = false, devicePub: String = "",
                sig: String = "") {
        self.v = Self.version
        self.confirm = confirm
        self.request = request
        self.context = context
        self.values = values
        self.bound = bound
        self.approvedAt = approvedAt
        self.mint = mint
        self.devicePub = devicePub
        self.sig = sig
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        v = try c.decode(Int.self, forKey: .v)
        confirm = try c.decode(String.self, forKey: .confirm)
        request = try c.decodeIfPresent(String.self, forKey: .request) ?? ""
        context = try c.decodeIfPresent(String.self, forKey: .context) ?? ""
        values = try c.decodeIfPresent([String: String].self, forKey: .values) ?? [:]
        bound = try c.decodeIfPresent([String: String].self, forKey: .bound) ?? [:]
        approvedAt = try c.decodeIfPresent(Int64.self, forKey: .approvedAt) ?? 0
        mint = try c.decodeIfPresent(Bool.self, forKey: .mint) ?? false
        devicePub = try c.decodeIfPresent(String.self, forKey: .devicePub) ?? ""
        sig = try c.decodeIfPresent(String.self, forKey: .sig) ?? ""
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(v, forKey: .v)
        try c.encode(confirm, forKey: .confirm)
        try c.encode(request, forKey: .request)
        try c.encode(context, forKey: .context)
        try c.encode(values, forKey: .values)
        if !bound.isEmpty { try c.encode(bound, forKey: .bound) }
        try c.encode(approvedAt, forKey: .approvedAt)
        if mint { try c.encode(mint, forKey: .mint) }
        try c.encode(devicePub, forKey: .devicePub)
        try c.encode(sig, forKey: .sig)
    }

    /// `Envelope.Statement`: what `sig` signs; a mint's envelope adds one field, "mint", so any other envelope signs
    /// exactly what it signed before the mark existed.
    public func statement(hub: String, module: String, receiver: String, keyKID: String) -> Data {
        var f = [ConfirmFormat.Label.envelopeSig, hub, module, receiver, keyKID, confirm, request, context]
        for m in [values, bound] {
            f.append(ConfirmFormat.number(Int64(m.count)))
            for k in ConfirmFormat.sortedKeys(m) { f += [k, m[k] ?? ""] }
        }
        f.append(ConfirmFormat.number(approvedAt))
        if mint { f.append("mint") }
        return ConfirmFormat.tuple(f)
    }

    /// `EnvelopeInfo`: the HPKE info for `receiver` of `module` on `hub`, the short-lived key `keyKID`, and the
    /// confirmation's item id.
    public static func info(hub: String, module: String, receiver: String, keyKID: String, confirm: String) -> Data {
        ConfirmFormat.tuple([ConfirmFormat.Label.envelope, hub, module, receiver, keyKID, confirm])
    }

    /// `SealEnvelope`: signs the envelope with the device signing key through `sign` (whose public key is
    /// `signPub`), and seals it to the receiver's short-lived key (65 bytes). Above `maxPlain` it is `tooLarge`.
    public func seal(to key: Data, hub: String, module: String, receiver: String, signPub: Data,
                     sign: (Data) throws -> Data) throws(ConfirmFormatError) -> String {
        let kid = ConfirmFormat.kid(key)
        var e = self
        e.devicePub = ConfirmFormat.encode(signPub)
        // The statement holds every value in plain text: wiped as the JSON is (best effort).
        var statement = e.statement(hub: hub, module: module, receiver: receiver, keyKID: kid)
        defer { ConfirmFormat.wipe(&statement) }
        let signature: Data
        do {
            signature = try sign(statement)
        } catch {
            throw .signature
        }
        e.sig = ConfirmFormat.encode(signature)
        var plain = try DeviceBundle.json(e)
        defer { ConfirmFormat.wipe(&plain) }
        guard plain.count <= Self.maxPlain else { throw .tooLarge }
        var padded = ConfirmFormat.pad(plain, block: Self.padding)
        defer { ConfirmFormat.wipe(&padded) }
        let ct = try ConfirmFormat.seal(to: key, info: Self.info(hub: hub, module: module, receiver: receiver,
                                                                 keyKID: kid, confirm: confirm), plain: padded)
        return Self.prefix + kid + "." + ConfirmFormat.encode(ct)
    }

    /// `ParseEnvelope`: the receiver key's id and the ciphertext; checks the form only.
    public static func parse(_ value: String) throws(ConfirmFormatError) -> (kid: String, ciphertext: Data) {
        let (kid, ct) = try ConfirmFormat.cut(value, prefix: prefix, maxLength: maxLength)
        let body = ct.count - ConfirmFormat.encLength - ConfirmFormat.tagLength
        guard body >= padding, body % padding == 0, body <= maxPlain else { throw .format }
        return (kid, ct)
    }

    /// `OpenEnvelope`, what a receiver does (tests and the fake hub's receiver): opens with the short-lived private
    /// key, checks the confirmation id and the device's signature.
    public static func open(_ value: String, with key: P256.KeyAgreement.PrivateKey, hub: String, module: String,
                            receiver: String, confirm: String) throws(ConfirmFormatError) -> ConfirmEnvelope {
        let (kid, ct) = try parse(value)
        guard kid == ConfirmFormat.kid(key.publicKey.x963Representation) else { throw .unknownKey }
        let padded = try ConfirmFormat.open(ct, with: key, info: info(hub: hub, module: module, receiver: receiver,
                                                                      keyKID: kid, confirm: confirm))
        guard let e = try? JSONDecoder().decode(ConfirmEnvelope.self, from: ConfirmFormat.unpad(padded)),
              e.v == version, e.confirm == confirm
        else { throw .open }
        let pub = try ConfirmFormat.decodeKey(e.devicePub)
        guard let sig = ConfirmFormat.decode(e.sig) else { throw .signature }
        try ConfirmFormat.verify(key: pub, message: e.statement(hub: hub, module: module, receiver: receiver,
                                                                keyKID: kid), signature: sig)
        return e
    }
}
