import Foundation

// The session side of pushes and calls (docs/PUSH.md, "Devices" and "Switches"): the device API's bodies and answers,
// the person's switches, and the public call API's state.

/// The platform of a device: the iPhone app or its watch app, which this app registers, or another app's device the
/// hub lists with them. A platform this app does not know never fails a device list: it is `other`.
public enum PushPlatform: Sendable, Hashable, Codable, RawRepresentable {
    case ios
    case watchos
    /// The Android app's phone (docs/PUSH.md, "Android"): listed, never registered by this app.
    case android
    /// A platform this app does not know, as the hub wrote it.
    case other(String)

    public init(rawValue: String) {
        switch rawValue {
        case "ios": self = .ios
        case "watchos": self = .watchos
        case "android": self = .android
        default: self = .other(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .ios: "ios"
        case .watchos: "watchos"
        case .android: "android"
        case .other(let s): s
        }
    }

    /// The iPhone app or its watch app: a device this app knows how it rings and what it tests.
    public var isApple: Bool { self == .ios || self == .watchos }

    public init(from decoder: Decoder) throws {
        self.init(rawValue: try decoder.singleValueContainer().decode(String.self))
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

/// Which APNs environment a device's tokens belong to.
public enum PushEnvironment: String, Sendable, Hashable, Codable {
    /// TestFlight and the App Store.
    case production
    /// A development build.
    case sandbox
}

/// A kind a module may notify with (its manifest's `notify`), and the kind of a test push (`alert`, `call`).
public enum NotifyKind: String, Sendable, Hashable, Codable, CaseIterable {
    case alert
    case call
    /// Confirmations: a hub lists it among a module's kinds when the person may silence the module's confirmation
    /// pushes (docs/PUSH.md, "Switches"); an older hub never does.
    case confirm
}

/// A device of the viewer on this hub, as every device API answers it. Never carries a token, a key or the secret.
public struct PushDevice: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var platform: PushPlatform
    /// `iPhone`, `Apple Watch` or another app's kind (`Android phone`): the kind of device.
    public var name: String
    /// «Звонить на это устройство».
    public var ring: Bool
    /// The device has an alert token, so it shows alerts.
    public var alerts: Bool
    public var createdAt: Date?
    /// The last push sent to it or update from it.
    public var lastUsedAt: Date?
    /// The device keys' fingerprints and when they were set: only a device with keys can confirm.
    public var keys: DeviceKeysInfo?

    enum CodingKeys: String, CodingKey {
        case id, platform, name, ring, alerts, keys
        case createdAt = "created_at"
        case lastUsedAt = "last_used_at"
    }

    public init(id: String, platform: PushPlatform, name: String, ring: Bool, alerts: Bool, createdAt: Date? = nil,
                lastUsedAt: Date? = nil, keys: DeviceKeysInfo? = nil) {
        self.id = id
        self.platform = platform
        self.name = name
        self.ring = ring
        self.alerts = alerts
        self.createdAt = createdAt
        self.lastUsedAt = lastUsedAt
        self.keys = keys
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        platform = try c.decode(PushPlatform.self, forKey: .platform)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        ring = try c.decodeIfPresent(Bool.self, forKey: .ring) ?? true
        alerts = try c.decodeIfPresent(Bool.self, forKey: .alerts) ?? false
        createdAt = try c.decodeIfPresent(Date.self, forKey: .createdAt)
        lastUsedAt = try c.decodeIfPresent(Date.self, forKey: .lastUsedAt)
        keys = try? c.decodeIfPresent(DeviceKeysInfo.self, forKey: .keys)
    }
}

/// The body of `PUT /api/me/devices/{device}`: a new device, or new values for one of the viewer's.
public struct DeviceRegistration: Sendable, Hashable, Encodable {
    public var platform: PushPlatform
    /// The bundle the hub's `FH_APP_BUNDLES` names for the platform.
    public var bundle: String
    public var env: PushEnvironment
    /// Hex of the PushKit token: required to ring the device.
    public var voipToken: String?
    /// Hex of the notification token: required for alerts. A `watchos` device's only on a hub whose discovery says
    /// `watch_alerts` (an older one refuses it with 400).
    public var alertToken: String?
    /// Standard base64 of the device's 32-byte seal key. The hub never returns it.
    public var sealKey: String
    /// `iPhone` or `Apple Watch`, never the person's own name for the device.
    public var name: String
    /// Nil leaves the hub's value (on creation: on).
    public var ring: Bool?
    /// The device keys and their proof: an iPhone's, only on a hub whose discovery says `confirm`. Nil keeps the
    /// hub's.
    public var keys: DeviceKeysWire?
    /// What kinds of confirmation this iPhone can approve beyond the plain ones (`confirm_features`, e.g.
    /// `ConfirmTrust.feature`): sent with the keys. Nil sends none; a hub that predates it ignores it.
    public var confirmFeatures: [String]?
    /// The BCP 47 tag of the language the app shows the hub in (the tag it passes as `?lang=`): the hub writes its own
    /// alerts (the tunnel's) in it (UI0 §2.4). Nil leaves the hub's value; a hub that predates it ignores it.
    public var lang: String?

    enum CodingKeys: String, CodingKey {
        case platform, bundle, env, name, ring, keys, lang
        case confirmFeatures = "confirm_features"
        case voipToken = "voip_token"
        case alertToken = "alert_token"
        case sealKey = "seal_key"
    }

    public init(platform: PushPlatform, bundle: String, env: PushEnvironment, voipToken: String?, alertToken: String?,
                sealKey: String, name: String, ring: Bool? = nil) {
        self.platform = platform
        self.bundle = bundle
        self.env = env
        self.voipToken = voipToken
        self.alertToken = alertToken
        self.sealKey = sealKey
        self.name = name
        self.ring = ring
    }

    /// The registration of a device entry the app made: its platform and seal key, the name of its kind.
    public init(entry: PushDeviceEntry, bundle: String, env: PushEnvironment, voipToken: Data?, alertToken: Data?,
                ring: Bool? = nil) {
        self.init(platform: entry.platform, bundle: bundle, env: env, voipToken: voipToken.map(PushToken.hex),
                  alertToken: alertToken.map(PushToken.hex), sealKey: entry.sealKey.base64EncodedString(),
                  name: entry.platform.deviceName, ring: ring)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(platform, forKey: .platform)
        try c.encode(bundle, forKey: .bundle)
        try c.encode(env, forKey: .env)
        try c.encodeIfPresent(voipToken, forKey: .voipToken)
        try c.encodeIfPresent(alertToken, forKey: .alertToken)
        try c.encode(sealKey, forKey: .sealKey)
        try c.encode(name, forKey: .name)
        try c.encodeIfPresent(ring, forKey: .ring)
        try c.encodeIfPresent(keys, forKey: .keys)
        try c.encodeIfPresent(confirmFeatures, forKey: .confirmFeatures)
        try c.encodeIfPresent(lang, forKey: .lang)
    }

    /// `tag` when the hub takes it as a device's `lang`: `^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,3}$`, at most 35
    /// characters; nil otherwise.
    public static func languageTag(_ tag: String) -> String? {
        guard tag.count <= 35 else { return nil }
        let parts = tag.split(separator: "-", omittingEmptySubsequences: false)
        guard let first = parts.first, (2...3).contains(first.count), first.allSatisfy({ $0.isASCII && $0.isLetter }),
              parts.count <= 4,
              parts.dropFirst().allSatisfy({ (1...8).contains($0.count) && $0.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber) } })
        else { return nil }
        return tag
    }
}

extension PushPlatform {
    /// The `name` a device of this platform registers with (the hub's name of the kind for another app's device).
    public var deviceName: String {
        switch self {
        case .ios: "iPhone"
        case .watchos: "Apple Watch"
        case .android: "Android phone"
        case .other(let s): s
        }
    }
}

/// The answer of `PUT /api/me/devices/{device}`: the device, and on creation (201) its secret, shown this once. Keep
/// the secret in the device's `PushDeviceEntry`; it is the device's own credential for its token updates.
public struct DeviceRegistered: Sendable, Hashable, Decodable, CustomStringConvertible {
    public var device: PushDevice
    /// 43 characters of base64url, only for a new device. Never log it.
    public var secret: String?

    public init(device: PushDevice, secret: String? = nil) {
        self.device = device
        self.secret = secret
    }

    /// Never prints the secret.
    public var description: String {
        "DeviceRegistered(\(device.id), secret: \(secret == nil ? "none" : "<redacted>"))"
    }
}

/// A module among the viewer's services that declares `notify`, with the viewer's switches.
public struct NotifyModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// The manifest's kinds: only a declared kind has a switch.
    public var kinds: [NotifyKind]
    /// «Уведомления»; meaningful only when `kinds` has `alert`. A switch never set is on.
    public var alert: Bool
    /// «Звонки»; meaningful only when `kinds` has `call`.
    public var call: Bool
    /// The push of the module's confirmations; meaningful only when `kinds` has `confirm`. Off, the hub still takes
    /// them (they wait in the app's list) but sends no push.
    public var confirm: Bool

    enum CodingKeys: String, CodingKey { case id, name, kinds, alert, call, confirm }

    public init(id: String, name: String, kinds: [NotifyKind], alert: Bool = true, call: Bool = true,
                confirm: Bool = true) {
        self.id = id
        self.name = name
        self.kinds = kinds
        self.alert = alert
        self.call = call
        self.confirm = confirm
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        // A kind this app does not know is left out: it has no switch here.
        kinds = try c.decodeList([String].self, forKey: .kinds).compactMap(NotifyKind.init(rawValue:))
        alert = try c.decodeIfPresent(Bool.self, forKey: .alert) ?? true
        call = try c.decodeIfPresent(Bool.self, forKey: .call) ?? true
        confirm = try c.decodeIfPresent(Bool.self, forKey: .confirm) ?? true
    }

    /// The module declares `kind`.
    public func declares(_ kind: NotifyKind) -> Bool { kinds.contains(kind) }
}

/// `GET /api/me/notify`: whether the hub sends pushes at all, the viewer's switches and devices.
public struct NotifySettings: Sendable, Hashable, Codable {
    public var push: Bool
    public var modules: [NotifyModule]
    public var devices: [PushDevice]

    enum CodingKeys: String, CodingKey { case push, modules, devices }

    public init(push: Bool, modules: [NotifyModule], devices: [PushDevice]) {
        self.push = push
        self.modules = modules
        self.devices = devices
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        push = try c.decodeIfPresent(Bool.self, forKey: .push) ?? false
        modules = try c.decodeList([NotifyModule].self, forKey: .modules)
        devices = try c.decodeList([PushDevice].self, forKey: .devices)
    }
}

/// `GET /api/notify/public/v1/calls/{call}`: where a call is.
public struct CallState: Sendable, Hashable, Codable {
    /// The call's phase.
    public enum Phase: Sendable, Hashable, Codable {
        case ringing
        case answered
        case declined
        case missed
        /// A state this app does not know: treat it as over.
        case other(String)

        public init(wire: String) {
            switch wire {
            case "ringing": self = .ringing
            case "answered": self = .answered
            case "declined": self = .declined
            case "missed": self = .missed
            default: self = .other(wire)
            }
        }

        public var wire: String {
            switch self {
            case .ringing: "ringing"
            case .answered: "answered"
            case .declined: "declined"
            case .missed: "missed"
            case .other(let s): s
            }
        }

        public init(from decoder: Decoder) throws {
            self.init(wire: try decoder.singleValueContainer().decode(String.self))
        }

        public func encode(to encoder: Encoder) throws {
            var c = encoder.singleValueContainer()
            try c.encode(wire)
        }
    }

    public var state: Phase
    /// The kind of device that answered or declined (`iPhone`), when it is over that way.
    public var device: String?

    public init(state: Phase, device: String? = nil) {
        self.state = state
        self.device = device
    }

    /// The call still rings: keep ringing here.
    public var isRinging: Bool { state == .ringing }
}

/// APNs device tokens as the hub takes them.
public enum PushToken {
    /// Lowercase hex of a token's bytes.
    public static func hex(_ token: Data) -> String {
        token.map { String(format: "%02x", $0) }.joined()
    }
}
