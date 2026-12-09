import CryptoKit
import Foundation
import Security

/// App connect: the app opens the hub's own web page in a system sheet, the person signs in there with their own
/// passkey, and a one-time code comes back through the sheet's callback (OAuth for native apps, RFC 8252, with PKCE,
/// RFC 7636). The code is worthless without the verifier that only this app run holds.
///
/// The steps, as the app runs them:
/// 1. `AppConnectPKCE.make()`: a verifier, its challenge and a state.
/// 2. `AppConnect.sheetURL(...)`: the URL the `ASWebAuthenticationSession` opens.
/// 3. `AppConnectCallback(url:appScheme:expecting:)`: the sheet's callback, strictly parsed, its state checked.
/// 4. `HubAPI.exchangeAppConnect(code:verifier:)`: the code and verifier for a device-link token, redeemed as any
///    device link (`registerBegin`, then `AppAuthenticator.register(... verification: .appConnectGrant)`).
public enum AppConnect {
    /// The sheet's URL for a person who has an account: `<origin>/connect-app#c=<challenge>&s=<state>`. The values
    /// travel in the fragment, so no proxy log or `Referer` holds them.
    public static func sheetURL(hub: HubOrigin, pkce: AppConnectPKCE) -> URL {
        url(hub: hub, path: "/connect-app", fragment: "c=\(pkce.challenge)&s=\(pkce.state)")
    }

    /// The sheet's URL for a one-time link (an invite, a device link or a recovery link) the app scanned or pasted:
    /// `<origin>/join#t=<token>&c=<challenge>&s=<state>`. The hub is the link's own.
    public static func sheetURL(joining link: HubLink, pkce: AppConnectPKCE) -> URL? {
        guard let token = link.token else { return nil }
        return url(hub: link.hub, path: "/join", fragment: "t=\(token.value)&c=\(pkce.challenge)&s=\(pkce.state)")
    }

    private static func url(hub: HubOrigin, path: String, fragment: String) -> URL {
        // `hub.string` is a checked ASCII origin and the rest is base64url: the URL always exists.
        guard let url = URL(string: hub.string + path + "#" + fragment) else {
            preconditionFailure("an app connect URL from checked parts")
        }
        return url
    }
}

/// The PKCE values of one connect attempt. The verifier is a secret: its description is redacted and it goes only to
/// `HubAPI.exchangeAppConnect`.
public struct AppConnectPKCE: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible,
    CustomReflectable {
    /// Length of a verifier and a challenge: 43 base64url characters.
    public static let valueLength = 43

    /// 32 random bytes, base64url without padding (43 characters).
    public let verifier: String
    /// `base64url(SHA-256(ASCII of the verifier))` (43 characters).
    public let challenge: String
    /// 16 random bytes, base64url (22 characters): checked against the callback's.
    public let state: String

    /// A new set from the system's random source. Throws only if the system has no randomness.
    public static func make() throws -> AppConnectPKCE {
        try make(random: Self.systemRandom)
    }

    /// With a given random source (`random(count)` returns `count` bytes), for tests.
    static func make(random: (Int) throws -> Data) throws -> AppConnectPKCE {
        AppConnectPKCE(checkedVerifier: WebAuthnWire.base64URL(try random(32)),
                       state: WebAuthnWire.base64URL(try random(16)))
    }

    /// A set from a known verifier and state. The verifier must be 43 base64url characters and the state 16 to 64.
    public init?(verifier: String, state: String) {
        guard Self.isBase64URL(verifier, length: Self.valueLength...Self.valueLength),
              Self.isBase64URL(state, length: 16...64)
        else { return nil }
        self.verifier = verifier
        self.state = state
        self.challenge = Self.challenge(for: verifier)
    }

    /// RFC 7636 section 4.2, method `S256`: `base64url(SHA-256(ASCII(verifier)))`.
    public static func challenge(for verifier: String) -> String {
        WebAuthnWire.base64URL(Data(SHA256.hash(data: Data(verifier.utf8))))
    }

    public var description: String { "AppConnectPKCE(redacted)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: ["state": state]) }

    private init(checkedVerifier verifier: String, state: String) {
        self.verifier = verifier
        self.state = state
        self.challenge = Self.challenge(for: verifier)
    }

    static func isBase64URL(_ text: String, length: ClosedRange<Int>) -> Bool {
        let bytes = text.utf8
        return length.contains(bytes.count) && bytes.allSatisfy(LinkASCII.isBase64URL)
    }

    private static func systemRandom(_ count: Int) throws -> Data {
        var bytes = [UInt8](repeating: 0, count: count)
        guard SecRandomCopyBytes(kSecRandomDefault, count, &bytes) == errSecSuccess else {
            throw AppConnectError.noRandomness
        }
        return Data(bytes)
    }
}

/// Why app connect could not start.
public enum AppConnectError: Error, Equatable, Sendable {
    /// The system's random source failed.
    case noRandomness
}

/// What the sheet's callback says: `<scheme>://connect?code=<43>&state=<s>` or
/// `<scheme>://connect?error=cancelled&state=<s>`. Parsing is strict and the state is checked in the same step.
public enum AppConnectCallback: Sendable, Hashable {
    /// The person approved: the one-time code, to exchange together with the verifier.
    case approved(code: Code)
    /// The person tapped Cancel on the page: go back quietly.
    case cancelled

    /// A one-time code: 43 base64url characters. A secret: its description is redacted; send `value` only to
    /// `HubAPI.exchangeAppConnect`.
    public struct Code: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
        /// The code as the callback carried it.
        public let value: String

        public var description: String { "AppConnectCallback.Code(redacted)" }
        public var debugDescription: String { description }
        public var customMirror: Mirror { Mirror(self, children: [:]) }
    }

    /// Why a callback is refused.
    public enum ParseError: Error, Equatable, Sendable {
        /// Not the app's scheme, not host `connect`, not an empty path, or carrying a fragment, user info or a port.
        case notAConnectCallback
        /// Not exactly `code` and `state`, or `error` and `state`; or a name twice.
        case badParameters
        /// `code` is not 43 base64url characters.
        case badCode
        /// `state` is not 16 to 64 base64url characters.
        case badState
        /// `error` is something other than `cancelled`.
        case unknownError
        /// The callback's state is not the one this attempt made: not ours, so nothing in it is used.
        case stateMismatch
    }

    /// Parses `url` and checks its state against `expecting` (the state this attempt made), in this order: the shape,
    /// then the state. Either way a refused callback gives nothing to use.
    ///
    /// - Parameter appScheme: the app's custom URL scheme, without `://`.
    public init(url: URL, appScheme: String, expecting state: String) throws(ParseError) {
        let parsed = try Self.parse(url.absoluteString, appScheme: appScheme)
        guard Self.sameState(parsed.state, state) else { throw .stateMismatch }
        self = parsed.callback
    }

    /// Parses `url` without a state check. The caller must check the returned state (`init(url:appScheme:expecting:)`
    /// does both).
    public static func parse(url: URL, appScheme: String) throws(ParseError) -> (callback: AppConnectCallback,
                                                                                  state: String) {
        try parse(url.absoluteString, appScheme: appScheme)
    }

    private static func parse(_ text: String, appScheme: String) throws(ParseError)
        -> (callback: AppConnectCallback, state: String) {
        let bytes = Array(text.utf8)
        guard bytes.allSatisfy(LinkASCII.isVisible), let colon = bytes.firstIndex(of: LinkASCII.colon),
              LinkASCII.lowercased(bytes[..<colon]) == appScheme.lowercased(),
              !appScheme.isEmpty, bytes[(colon + 1)...].starts(with: [LinkASCII.slash, LinkASCII.slash])
        else { throw .notAConnectCallback }
        let rest = bytes[(colon + 3)...]
        // Host `connect`, then `?`: no path, no fragment, no user info, no port.
        let hostEnd = rest.firstIndex(where: LinkASCII.endsAuthority) ?? rest.endIndex
        guard LinkASCII.lowercased(rest[..<hostEnd]) == "connect", hostEnd < rest.endIndex,
              rest[hostEnd] == LinkASCII.question
        else { throw .notAConnectCallback }
        let query = rest[(hostEnd + 1)...]
        guard !query.contains(LinkASCII.hash), !query.contains(LinkASCII.question) else {
            throw .notAConnectCallback
        }

        var values: [String: String] = [:]
        for pair in query.split(separator: LinkASCII.ampersand, omittingEmptySubsequences: false) {
            guard let equals = pair.firstIndex(of: LinkASCII.equals) else { throw .badParameters }
            let name = String(decoding: pair[..<equals], as: UTF8.self)
            let value = String(decoding: pair[(equals + 1)...], as: UTF8.self)
            guard ["code", "state", "error"].contains(name), values[name] == nil else { throw .badParameters }
            values[name] = value
        }
        guard values.count == 2, let state = values["state"] else { throw .badParameters }
        guard AppConnectPKCE.isBase64URL(state, length: 16...64) else { throw .badState }
        if let code = values["code"] {
            guard AppConnectPKCE.isBase64URL(code, length: AppConnectPKCE.valueLength...AppConnectPKCE.valueLength)
            else { throw .badCode }
            return (.approved(code: Code(value: code)), state)
        }
        guard let error = values["error"] else { throw .badParameters }
        guard error == "cancelled" else { throw .unknownError }
        return (.cancelled, state)
    }

    /// A comparison that does not stop at the first difference.
    private static func sameState(_ lhs: String, _ rhs: String) -> Bool {
        let a = Array(lhs.utf8), b = Array(rhs.utf8)
        guard a.count == b.count else { return false }
        return zip(a, b).reduce(UInt8(0)) { $0 | ($1.0 ^ $1.1) } == 0
    }
}

/// `POST /api/auth/app-connect/token`: a device-link token, from the callback's code and the verifier.
public struct AppConnectToken: Sendable, Hashable, Codable, CustomStringConvertible, CustomDebugStringConvertible,
    CustomReflectable {
    /// The device-link token (43 base64url characters): redeem it as any device link. A secret.
    public var token: String
    /// When the token stops working (10 minutes after the exchange).
    public var expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case token
        case expiresAt = "expires_at"
    }

    public init(token: String, expiresAt: Date) {
        self.token = token
        self.expiresAt = expiresAt
    }

    public var description: String { "AppConnectToken(redacted)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: ["expiresAt": expiresAt]) }
}
