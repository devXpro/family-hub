import Foundation

// The wire of confirmations (docs/CONTRACT.md "Confirmations", docs/PUSH.md "Confirmations" and "Device keys"): the
// module's item as the hub hands it to the phone, the phone's answer, the pending list of the session routes, and the
// device keys of the registration. Every string of an item is kept exactly as it came: the phone hashes it as written.

/// Who may approve a confirmation (`requires`).
public enum ConfirmRequires {
    public static let device = "device"
    public static let any = "any"
}

/// What the phone answers (`decision`), and the reasons of a denial or a failure (CONTRACT.md "The result").
public enum ConfirmDecision: String, Sendable, Hashable, Codable {
    case approved
    case denied
    case failed
}

/// The reasons of a denial or a failure.
public enum ConfirmReason: String, Sendable, Hashable, Codable {
    /// Denied: the person declined to trust a receiver the phone did not know.
    case untrusted
    /// Failed: the phone pinned another identity key for this receiver id.
    case receiverChanged = "receiver_changed"
    /// Failed: the short-lived key is expired, too long-lived or not signed by the identity.
    case receiverKey = "receiver_key"
    /// Failed: the bundle did not open (sealed for another module, account, person, form or key).
    case open
    /// Failed: `expect` does not hold.
    case mismatch
    /// Failed: the envelope would pass 4 KiB.
    case tooLarge = "too_large"
}

/// The receiver of an envelope (`bundle.receiver`).
public struct ConfirmReceiver: Sendable, Hashable, Codable {
    public var id: String
    public var name: String
    /// The long-term ECDSA P-256 key, base64url of 65 bytes.
    public var identity: String
    /// The short-lived P-256 key agreement key for this use.
    public var key: String
    /// When `key` expires, Unix seconds.
    public var keyExp: Int64
    public var keyNonce: String
    /// `identity`'s signature over the receiver key statement.
    public var keySig: String

    enum CodingKeys: String, CodingKey {
        case id, name, identity, key
        case keyExp = "key_exp"
        case keyNonce = "key_nonce"
        case keySig = "key_sig"
    }

    public init(id: String, name: String, identity: String, key: String, keyExp: Int64, keyNonce: String = "",
                keySig: String) {
        self.id = id
        self.name = name
        self.identity = identity
        self.key = key
        self.keyExp = keyExp
        self.keyNonce = keyNonce
        self.keySig = keySig
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        identity = try c.decode(String.self, forKey: .identity)
        key = try c.decode(String.self, forKey: .key)
        keyExp = try c.decode(Int64.self, forKey: .keyExp)
        keyNonce = try c.decodeIfPresent(String.self, forKey: .keyNonce) ?? ""
        keySig = try c.decode(String.self, forKey: .keySig)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(name, forKey: .name)
        try c.encode(identity, forKey: .identity)
        try c.encode(key, forKey: .key)
        try c.encode(keyExp, forKey: .keyExp)
        if !keyNonce.isEmpty { try c.encode(keyNonce, forKey: .keyNonce) }
        try c.encode(keySig, forKey: .keySig)
    }
}

/// The bundle a confirmation names (`bundle`): what the phone opens after the approval, and what it does with it.
public struct ConfirmBundleRef: Sendable, Hashable, Codable {
    /// The module form whose submission the bundle is.
    public var form: String
    /// `dsealed.v2.<kid>.<ciphertext>.<signature>`, exactly as the phone sealed and signed it.
    public var value: String
    /// Text field key → the value the bundle must carry bound in.
    public var expect: [String: String]
    public var receiver: ConfirmReceiver?
    /// The module's own, with a receiver only: printable ASCII the phone copies into the envelope.
    public var context: String
    /// Instead of a receiver: how many seconds the phone shows the values (1–30); 0 with a receiver.
    public var show: Int

    enum CodingKeys: String, CodingKey { case form, value, expect, receiver, context, show }

    public init(form: String, value: String, expect: [String: String] = [:], receiver: ConfirmReceiver? = nil,
                context: String = "", show: Int = 0) {
        self.form = form
        self.value = value
        self.expect = expect
        self.receiver = receiver
        self.context = context
        self.show = show
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        form = try c.decode(String.self, forKey: .form)
        value = try c.decode(String.self, forKey: .value)
        expect = try c.decodeIfPresent([String: String].self, forKey: .expect) ?? [:]
        receiver = try c.decodeIfPresent(ConfirmReceiver.self, forKey: .receiver)
        context = try c.decodeIfPresent(String.self, forKey: .context) ?? ""
        show = try c.decodeIfPresent(Int.self, forKey: .show) ?? 0
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(form, forKey: .form)
        try c.encode(value, forKey: .value)
        if !expect.isEmpty { try c.encode(expect, forKey: .expect) }
        try c.encodeIfPresent(receiver, forKey: .receiver)
        if !context.isEmpty { try c.encode(context, forKey: .context) }
        if show != 0 { try c.encode(show, forKey: .show) }
    }
}

/// A receiver's identity key to pin, with no values (`trust`): the module pairs one of its receivers (Go's
/// `contract.ConfirmTrust`). On approval the phone pins `identity` per (hub, module, `id`), in the same store as the
/// receivers of bundles, and answers a signed decision with no envelope.
public struct ConfirmTrust: Sendable, Hashable, Codable {
    public var id: String
    public var name: String
    /// The long-term ECDSA P-256 key, base64url of 65 bytes.
    public var identity: String

    public init(id: String, name: String, identity: String) {
        self.id = id
        self.name = name
        self.identity = identity
    }

    /// The feature a phone lists in its device registration (`confirm_features`) when it can approve one (Go's
    /// `contract.ConfirmFeatureTrust`).
    public static let feature = "trust"
}

/// A module's confirmation exactly as the hub took it (`item`): what the phone shows and hashes.
public struct ConfirmItem: Sendable, Hashable, Codable {
    /// The module's id of it (`vault:lr_7`); the hub's notification id is only the route's.
    public var id: String
    public var account: String
    public var person: String
    public var kind: String
    public var title: String
    public var lines: [String]
    public var code: String
    public var requires: String
    /// RFC 3339, as the module wrote it.
    public var createdAt: String
    public var expiresAt: String
    public var bundle: ConfirmBundleRef?
    /// A receiver to pin, never with a bundle.
    public var trust: ConfirmTrust?

    enum CodingKeys: String, CodingKey {
        case id, person, kind, title, lines, code, requires, bundle, trust
        case account = "acc"
        case createdAt = "created_at"
        case expiresAt = "expires_at"
    }

    public init(id: String, account: String, person: String, title: String, lines: [String] = [], code: String,
                requires: String, createdAt: String, expiresAt: String, bundle: ConfirmBundleRef? = nil,
                trust: ConfirmTrust? = nil) {
        self.id = id
        self.account = account
        self.person = person
        self.kind = "confirm"
        self.title = title
        self.lines = lines
        self.code = code
        self.requires = requires
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.bundle = bundle
        self.trust = trust
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        account = try c.decode(String.self, forKey: .account)
        person = try c.decode(String.self, forKey: .person)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        lines = try c.decodeIfPresent([String].self, forKey: .lines) ?? []
        code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
        requires = try c.decodeIfPresent(String.self, forKey: .requires) ?? ""
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt) ?? ""
        bundle = try c.decodeIfPresent(ConfirmBundleRef.self, forKey: .bundle)
        trust = try c.decodeIfPresent(ConfirmTrust.self, forKey: .trust)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(account, forKey: .account)
        try c.encode(person, forKey: .person)
        try c.encode(kind, forKey: .kind)
        try c.encode(title, forKey: .title)
        if !lines.isEmpty { try c.encode(lines, forKey: .lines) }
        try c.encode(code, forKey: .code)
        try c.encode(requires, forKey: .requires)
        try c.encode(createdAt, forKey: .createdAt)
        try c.encode(expiresAt, forKey: .expiresAt)
        try c.encodeIfPresent(bundle, forKey: .bundle)
        try c.encodeIfPresent(trust, forKey: .trust)
    }

    /// When it expires, read from `expires_at`; nil when that is not RFC 3339.
    public var expiresDate: Date? { ConfirmItem.parseTime(expiresAt) }

    /// When the module wrote it, read from `created_at`; nil when that is not RFC 3339.
    public var createdDate: Date? { ConfirmItem.parseTime(createdAt) }

    /// RFC 3339 with or without fractional seconds.
    static func parseTime(_ s: String) -> Date? { HubJSON.parseTime(s) }
}

/// `GET /api/notify/public/v1/confirms/{id}?cap=` (and the session's `GET /api/me/confirms/{id}?device=`): an open
/// confirmation with its item, or only the final state once it is settled.
public struct ConfirmDocument: Sendable, Hashable, Codable {
    /// `open`, or the final state (`approved`, `denied`, `failed`, `expired`, `no_devices`).
    public var state: String
    public var hub: String?
    /// The hub's notification id: the route's.
    public var id: String?
    public var module: String?
    public var moduleName: String?
    public var item: ConfirmItem?
    /// The device's capability, from the session route when `device` is the viewer's device it was sent to.
    public var cap: String?

    enum CodingKeys: String, CodingKey {
        case state, hub, id, module, item, cap
        case moduleName = "module_name"
    }

    public init(state: String, hub: String? = nil, id: String? = nil, module: String? = nil,
                moduleName: String? = nil, item: ConfirmItem? = nil, cap: String? = nil) {
        self.state = state
        self.hub = hub
        self.id = id
        self.module = module
        self.moduleName = moduleName
        self.item = item
        self.cap = cap
    }

    /// Still open: the person can decide.
    public var isOpen: Bool { state == "open" }
}

/// `POST /api/notify/public/v1/confirms/{id}/answer`: the phone's decision. An approval is always signed; a denial
/// or a failure may be.
public struct ConfirmAnswerBody: Sendable, Hashable, Codable, CustomStringConvertible {
    public var cap: String
    public var device: String
    public var decision: ConfirmDecision
    public var reason: String
    /// Unix milliseconds of the phone's clock.
    public var decidedAt: Int64
    public var deviceKey: String?
    public var envelope: String?
    public var sig: String?

    enum CodingKeys: String, CodingKey {
        case cap, device, decision, reason, envelope, sig
        case decidedAt = "decided_at"
        case deviceKey = "device_key"
    }

    public init(cap: String, device: String, decision: ConfirmDecision, reason: String = "", decidedAt: Int64,
                deviceKey: String? = nil, envelope: String? = nil, sig: String? = nil) {
        self.cap = cap
        self.device = device
        self.decision = decision
        self.reason = reason
        self.decidedAt = decidedAt
        self.deviceKey = deviceKey
        self.envelope = envelope
        self.sig = sig
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(cap, forKey: .cap)
        try c.encode(device, forKey: .device)
        try c.encode(decision, forKey: .decision)
        try c.encode(reason, forKey: .reason)
        try c.encode(decidedAt, forKey: .decidedAt)
        try c.encodeIfPresent(deviceKey, forKey: .deviceKey)
        try c.encodeIfPresent(envelope, forKey: .envelope)
        try c.encodeIfPresent(sig, forKey: .sig)
    }

    /// Signed: carries a key id and a signature.
    public var isSigned: Bool { sig != nil && deviceKey != nil }

    /// Never prints the capability or the envelope.
    public var description: String {
        "ConfirmAnswerBody(\(decision.rawValue)\(reason.isEmpty ? "" : "/\(reason)"), signed: \(isSigned), envelope: \(envelope != nil))"
    }
}

/// One of the viewer's open confirmations (`GET /api/me/confirms`): what the banner shows.
public struct PendingConfirm: Sendable, Hashable, Codable, Identifiable {
    public struct Receiver: Sendable, Hashable, Codable {
        public var name: String
        public var fingerprint: String

        public init(name: String, fingerprint: String) {
            self.name = name
            self.fingerprint = fingerprint
        }
    }

    /// The hub's notification id.
    public var id: String
    public var module: String
    public var moduleName: String
    public var title: String
    public var lines: [String]
    public var code: String
    public var requires: String
    public var createdAt: String
    public var expiresAt: String
    /// The web app may approve it.
    public var web: Bool
    public var receiver: Receiver?

    enum CodingKeys: String, CodingKey {
        case id, module, title, lines, code, requires, web, receiver
        case moduleName = "module_name"
        case createdAt = "created_at"
        case expiresAt = "expires_at"
    }

    public init(id: String, module: String, moduleName: String, title: String, lines: [String] = [], code: String,
                requires: String, createdAt: String, expiresAt: String, web: Bool = false,
                receiver: Receiver? = nil) {
        self.id = id
        self.module = module
        self.moduleName = moduleName
        self.title = title
        self.lines = lines
        self.code = code
        self.requires = requires
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.web = web
        self.receiver = receiver
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        module = try c.decodeIfPresent(String.self, forKey: .module) ?? ""
        moduleName = try c.decodeIfPresent(String.self, forKey: .moduleName) ?? module
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        lines = try c.decodeIfPresent([String].self, forKey: .lines) ?? []
        code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
        requires = try c.decodeIfPresent(String.self, forKey: .requires) ?? ""
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt) ?? ""
        web = try c.decodeIfPresent(Bool.self, forKey: .web) ?? false
        receiver = try c.decodeIfPresent(Receiver.self, forKey: .receiver)
    }

    /// When it expires; nil when `expires_at` is not RFC 3339.
    public var expiresDate: Date? { ConfirmItem.parseTime(expiresAt) }
    /// When the module wrote it; nil when `created_at` is not RFC 3339.
    public var createdDate: Date? { ConfirmItem.parseTime(createdAt) }
}

/// The public parts of the phone's two device keys and their proof, as `PUT /api/me/devices/{device}` carries them
/// under `keys` (docs/PUSH.md, "Device keys").
public struct DeviceKeysWire: Sendable, Hashable, Codable {
    /// The ECDSA P-256 signing key, base64url of 65 bytes.
    public var sign: String
    /// The P-256 key agreement key.
    public var agree: String
    /// `sign`'s signature over `ConfirmCrypto.keysStatement(hub, device, sign, agree)`.
    public var proof: String

    public init(sign: String, agree: String, proof: String) {
        self.sign = sign
        self.agree = agree
        self.proof = proof
    }
}

/// A device's keys as every device API answers them: the fingerprints and when they were set.
public struct DeviceKeysInfo: Sendable, Hashable, Codable {
    public var sign: String
    public var agree: String
    public var setAt: Date?

    enum CodingKeys: String, CodingKey {
        case sign, agree
        case setAt = "set_at"
    }

    public init(sign: String, agree: String, setAt: Date? = nil) {
        self.sign = sign
        self.agree = agree
        self.setAt = setAt
    }
}
