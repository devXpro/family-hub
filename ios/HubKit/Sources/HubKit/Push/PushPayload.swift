import CryptoKit
import Foundation

/// What a push says, once opened (docs/PUSH.md, "The sealed payload"). Unknown fields are ignored; empty ones are left
/// out on the wire and nil here.
public struct PushPayload: Sendable, Hashable, Codable {
    /// The kind of a push.
    public enum Kind: Sendable, Hashable, Codable {
        /// A module's call: a VoIP push.
        case call
        /// A module's alert: an alert push.
        case alert
        /// The hub's own test call or alert (no module, no title): the app shows and says its own words.
        case test
        /// A module's confirmation (docs/PUSH.md, "Confirmations"): a time-sensitive alert whose tap opens the
        /// confirmation sheet; the rest is fetched with `cap`.
        case confirm

        init?(wire: String) {
            switch wire {
            case "call": self = .call
            case "alert": self = .alert
            case "test": self = .test
            case "confirm": self = .confirm
            default: return nil
            }
        }

        var wire: String {
            switch self {
            case .call: "call"
            case .alert: "alert"
            case .test: "test"
            case .confirm: "confirm"
            }
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.singleValueContainer()
            let s = try c.decode(String.self)
            guard let k = Kind(wire: s) else {
                throw DecodingError.dataCorruptedError(in: c, debugDescription: "unknown kind \(s)")
            }
            self = k
        }

        public func encode(to encoder: Encoder) throws {
            var c = encoder.singleValueContainer()
            try c.encode(wire)
        }
    }

    /// The only version this app reads.
    public static let version = 1

    public var v: Int
    /// The hub's public URL.
    public var hub: String
    public var kind: Kind
    /// The notification's id; a call's id in the public call API.
    public var id: String
    public var module: String?
    public var moduleName: String?
    public var title: String?
    public var subtitle: String?
    public var body: String?
    /// What a call says when answered (else `title`, then `body`).
    public var speech: String?
    /// https only: a tap opens it.
    public var url: String?
    /// An alert's live session of `module` for the same person (never with `url`): a tap opens its viewer. Only an id
    /// of the hub's form (`LiveWire.isSessionID`) is kept; anything else reads as none.
    public var live: String?
    /// The time-sensitive interruption level.
    public var urgent: Bool
    /// When the hub sent the push, Unix milliseconds: a call's, and an alert's since the hub stamps them too.
    public var t0: Int64?
    /// When a call stops ringing, Unix milliseconds.
    public var exp: Int64?
    /// The device's capability for this call.
    public var cap: String?
    /// The public call API: `hub` + `/api/notify/public/v1`.
    public var api: String?
    /// A confirmation's short code (`^[A-Z0-9]{4,8}$`), shown in the notification's body.
    public var code: String?

    enum CodingKeys: String, CodingKey {
        case v, hub, kind, id, module, title, subtitle, body, speech, url, live, urgent, t0, exp, cap, api, code
        case moduleName = "module_name"
    }

    public init(hub: String, kind: Kind, id: String, module: String? = nil, moduleName: String? = nil,
                title: String? = nil, subtitle: String? = nil, body: String? = nil, speech: String? = nil,
                url: String? = nil, live: String? = nil, urgent: Bool = false, t0: Int64? = nil, exp: Int64? = nil,
                cap: String? = nil, api: String? = nil, code: String? = nil) {
        self.v = Self.version
        self.hub = hub
        self.kind = kind
        self.id = id
        self.module = module
        self.moduleName = moduleName
        self.title = title
        self.subtitle = subtitle
        self.body = body
        self.speech = speech
        self.url = url
        self.live = live
        self.urgent = urgent
        self.t0 = t0
        self.exp = exp
        self.cap = cap
        self.api = api
        self.code = code
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ k: CodingKeys) throws -> String? {
            let s = try c.decodeIfPresent(String.self, forKey: k)
            return s?.isEmpty == true ? nil : s
        }
        v = try c.decode(Int.self, forKey: .v)
        hub = try c.decode(String.self, forKey: .hub)
        kind = try c.decode(Kind.self, forKey: .kind)
        id = try c.decode(String.self, forKey: .id)
        module = try text(.module)
        moduleName = try text(.moduleName)
        title = try text(.title)
        subtitle = try text(.subtitle)
        body = try text(.body)
        speech = try text(.speech)
        url = try text(.url)
        live = try text(.live).flatMap { LiveWire.isSessionID($0) ? $0 : nil }
        urgent = try c.decodeIfPresent(Bool.self, forKey: .urgent) ?? false
        t0 = try c.decodeIfPresent(Int64.self, forKey: .t0)
        exp = try c.decodeIfPresent(Int64.self, forKey: .exp)
        cap = try text(.cap)
        api = try text(.api)
        code = try text(.code)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(v, forKey: .v)
        try c.encode(hub, forKey: .hub)
        try c.encode(kind, forKey: .kind)
        try c.encode(id, forKey: .id)
        try c.encodeIfPresent(module, forKey: .module)
        try c.encodeIfPresent(moduleName, forKey: .moduleName)
        try c.encodeIfPresent(title, forKey: .title)
        try c.encodeIfPresent(subtitle, forKey: .subtitle)
        try c.encodeIfPresent(body, forKey: .body)
        try c.encodeIfPresent(speech, forKey: .speech)
        try c.encodeIfPresent(url, forKey: .url)
        try c.encodeIfPresent(live, forKey: .live)
        if urgent { try c.encode(urgent, forKey: .urgent) }
        try c.encodeIfPresent(t0, forKey: .t0)
        try c.encodeIfPresent(exp, forKey: .exp)
        try c.encodeIfPresent(cap, forKey: .cap)
        try c.encodeIfPresent(api, forKey: .api)
        try c.encodeIfPresent(code, forKey: .code)
    }

    /// What a call reads aloud on answer: `speech`, else `title`, then `body`; nil for a test (the app's own words).
    public var spokenText: String? { speech ?? title ?? body }

    /// True when the payload carries any field only a call has (`t0` is not one: alerts carry it too).
    var hasCallFields: Bool { exp != nil || cap != nil || api != nil }
}

/// A call a device may answer: from a payload whose `api` was checked against the hub of its device entry, so its
/// base URL is that hub's. Only `PushOpener` (and `FakeHub`) make one.
public struct PushCall: Sendable, Hashable, CustomStringConvertible {
    /// The hub, from the device entry; the public call API is under it.
    public let origin: HubOrigin
    /// The call's id: the payload's `id`.
    public let id: String
    /// The device id the call rang on.
    public let device: String
    /// This device's capability for this call. Never log it.
    public let cap: String
    /// When the hub sent the push.
    public let t0: Date
    /// When it stops ringing.
    public let exp: Date

    init(origin: HubOrigin, id: String, device: String, cap: String, t0: Date, exp: Date) {
        self.origin = origin
        self.id = id
        self.device = device
        self.cap = cap
        self.t0 = t0
        self.exp = exp
    }

    /// The public call API's base: `<origin>/api/notify/public/v1`.
    public var api: URL { origin.url.appending(path: PushPublicPath.base) }

    /// The hub decides a call `missed` 15 seconds after `exp`; answers and declines are retried until then.
    public var answerDeadline: Date { exp.addingTimeInterval(15) }

    /// The call still rings at `now` (the app does not ring a call whose `exp` has passed).
    public func isRinging(at now: Date) -> Bool { now < exp }

    /// Never prints the capability.
    public var description: String { "PushCall(\(origin), \(id), \(device), exp \(HubJSON.formatTime(exp)))" }
}

/// A confirmation a device may decide: from a payload of kind `confirm` whose `api` was checked against the hub of
/// its device entry, or from the session's `GET /api/me/confirms/{id}?device=` (`init(origin:id:device:cap:module:)`).
public struct PushConfirmRef: Sendable, Hashable, CustomStringConvertible {
    /// The hub, from the device entry.
    public let origin: HubOrigin
    /// The hub's notification id: the route's.
    public let id: String
    /// The device id it was sent to.
    public let device: String
    /// This device's capability for it. Never log it.
    public let cap: String
    /// The module the push named.
    public let module: String?
    /// Its `expires_at`, from the push; nil from the session route.
    public let exp: Date?

    public init(origin: HubOrigin, id: String, device: String, cap: String, module: String?, exp: Date? = nil) {
        self.origin = origin
        self.id = id
        self.device = device
        self.cap = cap
        self.module = module
        self.exp = exp
    }

    /// The public notify API's base: `<origin>/api/notify/public/v1`.
    public var api: URL { origin.url.appending(path: PushPublicPath.base) }

    /// Never prints the capability.
    public var description: String { "PushConfirmRef(\(origin), \(id), \(device))" }
}

/// Why a push did not open. Whatever the reason, a VoIP push still goes to CallKit (as «Family Hub», ended at once)
/// and an alert keeps the app's own fallback words.
public enum PushOpenError: Error, Sendable, Hashable {
    /// `r` is not a device id, or `s` not standard base64 of at least a nonce and a tag.
    case malformed
    /// No device entry has the id `r` on this device.
    case unknownDevice
    /// The Keychain failed while looking the entry up.
    case keychain(Int32)
    /// The AEAD refused the bytes: another key, another app or device, or a changed byte.
    case cannotOpen
    /// The plaintext is not the payload's JSON.
    case notJSON
    /// `v` is not 1.
    case unsupportedVersion(Int)
    /// `hub` is not the hub of the device entry `r`.
    case wrongHub
    /// A call field is missing or malformed (`api`, `cap`, `t0`, `exp`), or a call has none.
    case badCall
    /// `api` is not `hub` + `/api/notify/public/v1`.
    case wrongAPI
    /// `url` is not an https URL.
    case badURL
}

/// The sealed payload's cipher (docs/PUSH.md): ChaCha20-Poly1305 with the device's key, a random 12-byte nonce and the
/// associated data `fhpush1|<bundle>|<device>`; the plaintext is the JSON and zero bytes up to the next multiple of
/// 256 (at least one); `s` is standard base64 of `nonce ‖ ciphertext ‖ tag`.
public enum PushSeal {
    /// The padding block.
    public static let block = 256
    /// The largest `s` this app opens, in bytes after base64 (the VoIP push is at most 5120 bytes in all).
    static let maxSealedBytes = 8 << 10

    /// `fhpush1|<bundle>|<device>` in ASCII.
    public static func associatedData(bundle: String, device: String) -> Data {
        Data("fhpush1|\(bundle)|\(device)".utf8)
    }

    /// Opens `s` and strips the trailing zero bytes: the payload's JSON.
    public static func open(_ s: String, key: Data, bundle: String, device: String) throws(PushOpenError) -> Data {
        try open(s, key: key, associatedData: associatedData(bundle: bundle, device: device))
    }

    /// Opens `s` with explicit associated data (the vectors' refusals name theirs).
    static func open(_ s: String, key: Data, associatedData aad: Data) throws(PushOpenError) -> Data {
        guard key.count == 32 else { throw .cannotOpen }
        guard s.utf8.count <= maxSealedBytes * 4 / 3 + 4, let raw = Data(base64Encoded: s), raw.count >= 12 + 16
        else { throw .malformed }
        let plain: Data
        do {
            let box = try ChaChaPoly.SealedBox(combined: raw)
            plain = try ChaChaPoly.open(box, using: SymmetricKey(data: key), authenticating: aad)
        } catch {
            throw .cannotOpen
        }
        return strip(plain)
    }

    /// Seals a payload as the hub does: its JSON, padded, under a random nonce (or `nonce`, for tests).
    public static func seal(_ payload: PushPayload, key: Data, bundle: String, device: String,
                            nonce: Data? = nil) throws -> String {
        let json = try HubJSON.encoder().encode(payload)
        return try seal(padded: pad(json), key: key, associatedData: associatedData(bundle: bundle, device: device),
                        nonce: nonce)
    }

    /// Seals bytes as they are (already padded).
    static func seal(padded: Data, key: Data, associatedData aad: Data, nonce: Data?) throws -> String {
        let n = try nonce.map { try ChaChaPoly.Nonce(data: $0) } ?? ChaChaPoly.Nonce()
        let box = try ChaChaPoly.seal(padded, using: SymmetricKey(data: key), nonce: n, authenticating: aad)
        return box.combined.base64EncodedString()
    }

    /// The JSON and zero bytes up to the next multiple of `block` (at least one).
    static func pad(_ json: Data) -> Data {
        json + Data(count: block - json.count % block)
    }

    /// The bytes without their trailing zero bytes.
    static func strip(_ padded: Data) -> Data {
        var end = padded.endIndex
        while end > padded.startIndex, padded[padded.index(before: end)] == 0 { end = padded.index(before: end) }
        return padded[padded.startIndex..<end]
    }
}

/// A push opened and checked.
public struct OpenedPush: Sendable, Hashable {
    /// The device entry `r` named.
    public let entry: PushDeviceEntry
    public let payload: PushPayload
    /// The call, for a payload with a call's fields (a module's call, a test call).
    public let call: PushCall?
    /// The confirmation, for a payload of kind `confirm`.
    public var confirm: PushConfirmRef? = nil

    /// The hub.
    public var origin: HubOrigin { entry.origin }
}

/// Opens the pushes of this app: looks the device entry of `r` up, opens `s` with its key, and checks what it says.
/// For the PushKit handler (VoIP pushes) and the Notification Service Extension (alerts).
public struct PushOpener: Sendable {
    public let store: any PushKeyStore
    /// This app's bundle id: `com.devxpro.familyhub` on the iPhone, `com.devxpro.familyhub.watchkitapp` on the watch.
    public let bundle: String

    public init(store: any PushKeyStore, bundle: String) {
        self.store = store
        self.bundle = bundle
    }

    /// Opens a push's `r` and `s` (its `userInfo` or VoIP dictionary).
    public func open(_ dictionary: [AnyHashable: Any]) throws(PushOpenError) -> OpenedPush {
        guard let r = dictionary["r"] as? String, let s = dictionary["s"] as? String else { throw .malformed }
        return try open(r: r, s: s)
    }

    /// Opens a push's `r` and `s`.
    public func open(r: String, s: String) throws(PushOpenError) -> OpenedPush {
        guard PushDeviceEntry.isDeviceID(r) else { throw .malformed }
        let found: PushDeviceEntry?
        do {
            found = try store.entry(deviceID: r)
        } catch let e as KeychainError {
            throw .keychain(e.status)
        } catch {
            throw .unknownDevice
        }
        guard let entry = found else { throw .unknownDevice }
        let json = try PushSeal.open(s, key: entry.sealKey, bundle: bundle, device: r)
        return try Self.check(json, entry: entry)
    }

    /// Reads and checks an opened payload's JSON for the device entry it was sealed to.
    static func check(_ json: Data, entry: PushDeviceEntry) throws(PushOpenError) -> OpenedPush {
        struct Version: Decodable { let v: Int }
        guard let version = try? JSONDecoder().decode(Version.self, from: json) else { throw .notJSON }
        guard version.v == PushPayload.version else { throw .unsupportedVersion(version.v) }
        guard let payload = try? JSONDecoder().decode(PushPayload.self, from: json) else { throw .notJSON }
        guard HubOrigin(payload.hub) == entry.origin else { throw .wrongHub }
        if let url = payload.url {
            guard let u = URL(string: url), u.scheme?.lowercased() == "https", u.host?.isEmpty == false else {
                throw .badURL
            }
        }
        var call: PushCall?
        if payload.kind == .confirm {
            // A confirmation: its capability, its expiry and the public API, checked as a call's; its module.
            guard let api = payload.api, let cap = payload.cap, let exp = payload.exp, let module = payload.module,
                  isCapability(cap)
            else { throw .badCall }
            let suffix = "/" + PushPublicPath.base
            guard api.hasSuffix(suffix), HubOrigin(String(api.dropLast(suffix.count))) == entry.origin else {
                throw .wrongAPI
            }
            let confirm = PushConfirmRef(origin: entry.origin, id: payload.id, device: entry.deviceID, cap: cap,
                                         module: module, exp: Date(timeIntervalSince1970: Double(exp) / 1000))
            return OpenedPush(entry: entry, payload: payload, call: nil, confirm: confirm)
        }
        // The kind decides: a call needs every call field; an alert may carry `t0` but no other call field; a test is
        // a call when it carries one (the test call), else an alert.
        if payload.kind == .alert, payload.hasCallFields { throw .badCall }
        if payload.kind == .call || (payload.kind == .test && payload.hasCallFields) {
            guard let api = payload.api, let cap = payload.cap, let t0 = payload.t0, let exp = payload.exp,
                  isCapability(cap), exp > t0
            else { throw .badCall }
            let suffix = "/" + PushPublicPath.base
            guard api.hasSuffix(suffix), HubOrigin(String(api.dropLast(suffix.count))) == entry.origin else {
                throw .wrongAPI
            }
            call = PushCall(origin: entry.origin, id: payload.id, device: entry.deviceID, cap: cap,
                            t0: Date(timeIntervalSince1970: Double(t0) / 1000),
                            exp: Date(timeIntervalSince1970: Double(exp) / 1000))
        }
        return OpenedPush(entry: entry, payload: payload, call: call)
    }

    /// 43 base64url characters (32 bytes without padding). The spelling is not checked further: the capability is
    /// the hub's opaque string, sent back as it came.
    static func isCapability(_ s: String) -> Bool {
        s.utf8.count == 43 && s.utf8.allSatisfy(LinkASCII.isBase64URL)
    }
}

/// The public paths of docs/PUSH.md.
enum PushPublicPath {
    /// Under the hub's origin.
    static let base = "api/notify/public/v1"
}
