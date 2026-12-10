import CryptoKit
import Foundation

// What the iPhone app and its watch app tell each other about the watch's pushes (ios/README.md, "The watch"), over
// WatchConnectivity's application context: each side sends its whole state, and the latest one wins. The watch has no
// session of its own: it makes a device entry per hub the iPhone has, the iPhone registers each with its session
// (docs/PUSH.md, "Devices") and hands the device's secret back, and from then on the watch sends its token changes
// itself, with that secret.
//
// The contexts hold seal keys and secrets: WatchConnectivity's channel is the system's own, encrypted, between one
// iPhone and its paired watch. Neither side logs them, and `description` never prints them.

/// The watch's device as the iPhone registers it: its PushKit token, its alert token, the APNs environment and its
/// bundle.
public struct WatchDevice: Sendable, Hashable, Codable {
    /// Lowercase hex of the watch's PushKit token; nil until the system gave one.
    public var voipToken: String?
    /// Lowercase hex of the watch's own notification token; nil until the system gave one, and in the report of a
    /// watch app older than 0.4.0 (the key is optional both ways). Sent only to a hub whose discovery says
    /// `watch_alerts`.
    public var alertToken: String?
    public var env: PushEnvironment
    /// The watch app's bundle (`com.devxpro.familyhub.watchkitapp`).
    public var bundle: String

    enum CodingKeys: String, CodingKey {
        case env, bundle
        case voipToken = "voip_token"
        case alertToken = "alert_token"
    }

    public init(voipToken: String?, alertToken: String? = nil, env: PushEnvironment, bundle: String) {
        self.voipToken = voipToken
        self.alertToken = alertToken
        self.env = env
        self.bundle = bundle
    }
}

/// What the watch tells the iPhone: its device, and its entry for each hub with how far it got.
public struct WatchReport: Sendable, Hashable, Codable, CustomStringConvertible {
    /// How far a watch entry got.
    public enum State: String, Sendable, Hashable, Codable {
        /// The watch has no secret for it: the iPhone registers it (again) with its session.
        case new
        /// The watch has its secret and sends its own token changes.
        case registered
        /// The hub refused the watch's secret (`404` on its own update): the iPhone forgets that secret and registers
        /// the entry again. `Entry.rejected` says which secret.
        case rejected
    }

    /// One watch entry: its public parts (never its secret) and its state.
    public struct Entry: Sendable, Hashable, Codable {
        /// The entry, `platform` `watchos`, `secret` always nil.
        public let entry: PushDeviceEntry
        public var state: State
        /// The tag (`WatchLink.tag`) of the secret the hub refused, with `rejected`.
        public var rejected: String?

        enum CodingKeys: String, CodingKey {
            case origin, state, rejected
            case deviceID = "device_id"
            case personID = "person_id"
            case sealKey = "seal_key"
        }

        /// An entry as the watch reports it: its secret left out.
        public init(_ entry: PushDeviceEntry, state: State, rejected: String? = nil) {
            var bare = entry
            bare.secret = nil
            self.entry = bare
            self.state = state
            self.rejected = state == .rejected ? rejected : nil
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            guard let entry = PushDeviceEntry(deviceID: try c.decode(String.self, forKey: .deviceID),
                                              origin: try c.decode(HubOrigin.self, forKey: .origin),
                                              personID: try c.decode(String.self, forKey: .personID),
                                              platform: .watchos, sealKey: try c.decode(Data.self, forKey: .sealKey))
            else {
                throw DecodingError.dataCorrupted(.init(codingPath: c.codingPath,
                                                        debugDescription: "a malformed watch entry"))
            }
            self.entry = entry
            state = try c.decode(State.self, forKey: .state)
            rejected = state == .rejected ? try c.decodeIfPresent(String.self, forKey: .rejected) : nil
        }

        public func encode(to encoder: Encoder) throws {
            var c = encoder.container(keyedBy: CodingKeys.self)
            try c.encode(entry.deviceID, forKey: .deviceID)
            try c.encode(entry.origin, forKey: .origin)
            try c.encode(entry.personID, forKey: .personID)
            try c.encode(entry.sealKey, forKey: .sealKey)
            try c.encode(state, forKey: .state)
            try c.encodeIfPresent(rejected, forKey: .rejected)
        }
    }

    public var device: WatchDevice
    public var entries: [Entry]

    public init(device: WatchDevice, entries: [Entry]) {
        self.device = device
        self.entries = entries
    }

    /// Never prints a seal key.
    public var description: String {
        "WatchReport(token: \(device.voipToken == nil ? "none" : "yes"), "
            + "alert token: \(device.alertToken == nil ? "none" : "yes"), \(device.env.rawValue), "
            + entries.map { "\($0.entry.deviceID.prefix(6))…:\($0.state.rawValue)" }.joined(separator: ", ") + ")"
    }
}

/// What the iPhone tells its watch: each hub it has, whether the watch should be registered there and how far it got,
/// the secrets the watch is still waiting for, and the watch entries it deleted.
public struct PhoneReport: Sendable, Hashable, Codable, CustomStringConvertible {
    /// Where the watch stands with one hub.
    public enum HubState: String, Sendable, Hashable, Codable {
        /// The iPhone registered the watch's entry: calls ring on the watch.
        case on
        /// The iPhone registers the watch here, as soon as the watch has told it its entry and token.
        case waiting
        /// This iPhone gets no calls from the hub (not allowed, removed, the hub sends none, signed out): nor does the
        /// watch. The watch forgets its entry there.
        case phoneOff = "phone_off"
        /// The watch's device was removed on the iPhone's «Уведомления и звонки»: the watch forgets its entry until it
        /// is turned on there again.
        case watchOff = "watch_off"

        /// The watch keeps (or makes) an entry for the hub.
        public var wantsEntry: Bool { self == .on || self == .waiting }
    }

    public struct Hub: Sendable, Hashable, Codable, Identifiable {
        public var origin: HubOrigin
        public var personID: String
        /// The hub's family name, as the iPhone's hub list shows it.
        public var name: String
        public var state: HubState
        /// The watch entry the iPhone keeps for this hub, if any.
        public var deviceID: String?
        /// That entry's secret, while the watch has not got it.
        public var secret: String?
        /// The hub takes the watch's own alert token (its discovery says `watch_alerts`): the watch's own token
        /// updates carry it there, and only there. A missing key is false (an iPhone app older than 0.4.0).
        public var watchAlerts: Bool

        public var id: String { "\(origin.string) \(personID)" }

        enum CodingKeys: String, CodingKey {
            case origin, name, state, secret
            case personID = "person_id"
            case deviceID = "device_id"
            case watchAlerts = "watch_alerts"
        }

        public init(origin: HubOrigin, personID: String, name: String, state: HubState, deviceID: String? = nil,
                    secret: String? = nil, watchAlerts: Bool = false) {
            self.origin = origin
            self.personID = personID
            self.name = name
            self.state = state
            self.deviceID = deviceID
            self.secret = secret
            self.watchAlerts = watchAlerts
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            origin = try c.decode(HubOrigin.self, forKey: .origin)
            personID = try c.decode(String.self, forKey: .personID)
            name = try c.decode(String.self, forKey: .name)
            state = try c.decode(HubState.self, forKey: .state)
            deviceID = try c.decodeIfPresent(String.self, forKey: .deviceID)
            secret = try c.decodeIfPresent(String.self, forKey: .secret)
            watchAlerts = try c.decodeIfPresent(Bool.self, forKey: .watchAlerts) ?? false
        }
    }

    public var hubs: [Hub]
    /// Watch entries the iPhone deleted at their hub (or refused to register): the watch forgets them and never reuses
    /// their ids. The most recent ones only.
    public var dropped: [String]

    public init(hubs: [Hub], dropped: [String] = []) {
        self.hubs = hubs
        self.dropped = dropped
    }

    /// Never prints a secret.
    public var description: String {
        "PhoneReport(" + hubs.map {
            "\($0.origin):\($0.state.rawValue)\($0.secret == nil ? "" : "+secret")\($0.watchAlerts ? "+alerts" : "")"
        }.joined(separator: ", ") + ", dropped \(dropped.count))"
    }
}

/// The application contexts that carry the reports, and the tag of a secret.
public enum WatchLink {
    /// The context key of the iPhone's report.
    public static let phoneKey = "fh.watch.phone.v1"
    /// The context key of the watch's report.
    public static let watchKey = "fh.watch.watch.v1"

    public static func context(_ report: PhoneReport) -> [String: Any] {
        [phoneKey: encode(report)]
    }

    public static func context(_ report: WatchReport) -> [String: Any] {
        [watchKey: encode(report)]
    }

    /// The iPhone's report in a context, if it holds a readable one.
    public static func phoneReport(from context: [String: Any]) -> PhoneReport? {
        (context[phoneKey] as? Data).flatMap { try? JSONDecoder().decode(PhoneReport.self, from: $0) }
    }

    /// The watch's report in a context, if it holds a readable one.
    public static func watchReport(from context: [String: Any]) -> WatchReport? {
        (context[watchKey] as? Data).flatMap { try? JSONDecoder().decode(WatchReport.self, from: $0) }
    }

    /// A short, one-way tag of a device secret: the first 16 base64url characters of its SHA-256. It says which secret
    /// the hub refused without repeating the secret.
    public static func tag(_ secret: String) -> String {
        String(WebAuthnWire.base64URL(Data(SHA256.hash(data: Data(secret.utf8)))).prefix(16))
    }

    static func encode<T: Encodable>(_ value: T) -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        // The reports are plain values: encoding cannot fail.
        return (try? encoder.encode(value)) ?? Data()
    }
}
