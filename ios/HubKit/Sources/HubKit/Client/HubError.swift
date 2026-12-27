import Foundation

/// An error code: the hub's `error` field, or one of HubKit's own for when no JSON answer came.
public enum HubErrorCode: Sendable, Hashable, CustomStringConvertible {
    /// 401: no session, or it ended. The caller signs in again (one system prompt) and repeats the request once.
    case noSession
    /// 403: the request needs a fresh passkey assertion. The caller steps up and repeats the request once.
    case stepUpRequired
    /// 403: the role does not allow it, or the CSRF header is missing (a client bug). Stop.
    case forbidden
    /// 403 at sign-in: the person's term has ended.
    case accessEnded
    /// 403: the recovery chain does not allow this issuer to recover this person.
    case recoveryRefused
    /// 403: a person-scoped module is switched off for the account; only a sign-out passes (the hub's own code).
    case moduleOff
    /// 403: a consent transaction opened in another browser (web only; listed for completeness).
    case otherBrowser
    /// 400: a permission that is no longer offered (an application with a permission catalog).
    case invalidPermission
    /// 404: gone, or out of reach. For a link: "this link is not valid any more".
    case notFound
    /// 400 at the app-connect exchange: the hub does not accept the app's attestation (App Attest). The code is not burned.
    case attestationInvalid
    /// 409: already exists, the last passkey, too many pending links; the message says which.
    case conflict
    /// 400: a field is wrong (the message names it), or a ceremony expired.
    case invalid
    /// 429: wait `retryAfter` seconds.
    case rateLimited
    /// 502: a module (or the deployer) failed; `module` and `reason` may say which and why.
    case upstream
    /// 422 from a tab action: the module refused it; `HubError.refusal` is its sentence for the person.
    case actionRefused
    /// 422 from a module form: the module refused it; `HubError.refusal` is its sentence, `refusalField` the field it
    /// names and `refusalCode` its code (`key_expired`: read the form again for a new key).
    case formRefused
    /// 409 from `DELETE /api/me`: the person is the family's last active owner (delete the family instead).
    case lastOwner
    /// 409 from `DELETE /api/me`: the person is the hub's superadmin (the operator manages that account).
    case superadmin
    /// 409 from the device API: this hub sends no pushes (its `push` is off).
    case pushOff
    /// 409 from `PUT /api/me/devices/{device}`: the device id belongs to another person (make a new entry).
    case deviceTaken
    /// 409 from `PUT /api/me/devices/{device}`: the person has 8 devices on this hub.
    case tooManyDevices
    /// 403 from a module form with fields sealed to the device: only the app on an iPhone may send it (a browser's
    /// session is refused before anything is read).
    case deviceRequired
    /// 500: something broke on the hub.
    case `internal`
    /// HubKit's: the hub did not answer, or answered something that is not its JSON (a proxy's error page).
    case unreachable
    /// HubKit's: the device has no network.
    case offline
    /// HubKit's: a JSON answer of the right status that does not have the expected shape.
    case badAnswer
    /// Any other code the hub sends.
    case other(String)

    /// Reads the hub's `error` field.
    public init(wire: String) {
        switch wire {
        case "no_session": self = .noSession
        case "step_up_required": self = .stepUpRequired
        case "forbidden": self = .forbidden
        case "access_ended": self = .accessEnded
        case "recovery_refused": self = .recoveryRefused
        case "module_off": self = .moduleOff
        case "other_browser": self = .otherBrowser
        case "invalid_permission": self = .invalidPermission
        case "not_found": self = .notFound
        case "conflict": self = .conflict
        case "last_owner": self = .lastOwner
        case "superadmin": self = .superadmin
        case "invalid": self = .invalid
        case "attestation_invalid": self = .attestationInvalid
        case "rate_limited": self = .rateLimited
        case "upstream": self = .upstream
        case "action_refused": self = .actionRefused
        case "form_refused": self = .formRefused
        case "push_off": self = .pushOff
        case "device_taken": self = .deviceTaken
        case "too_many_devices": self = .tooManyDevices
        case "device_required": self = .deviceRequired
        case "internal": self = .internal
        default: self = .other(wire)
        }
    }

    /// The code as the hub writes it; HubKit's own codes are `unreachable`, `offline` and `bad_answer`.
    public var wire: String {
        switch self {
        case .noSession: "no_session"
        case .stepUpRequired: "step_up_required"
        case .forbidden: "forbidden"
        case .accessEnded: "access_ended"
        case .recoveryRefused: "recovery_refused"
        case .moduleOff: "module_off"
        case .otherBrowser: "other_browser"
        case .invalidPermission: "invalid_permission"
        case .notFound: "not_found"
        case .conflict: "conflict"
        case .lastOwner: "last_owner"
        case .superadmin: "superadmin"
        case .invalid: "invalid"
        case .attestationInvalid: "attestation_invalid"
        case .rateLimited: "rate_limited"
        case .upstream: "upstream"
        case .actionRefused: "action_refused"
        case .formRefused: "form_refused"
        case .pushOff: "push_off"
        case .deviceTaken: "device_taken"
        case .tooManyDevices: "too_many_devices"
        case .deviceRequired: "device_required"
        case .internal: "internal"
        case .unreachable: "unreachable"
        case .offline: "offline"
        case .badAnswer: "bad_answer"
        case .other(let s): s
        }
    }

    public var description: String { wire }
}

/// A failed hub request. `code` decides what the app does (NATIVE.md "What a native client must handle"); the
/// English `message` is for logs, never for the screen: the app words errors with `HubErrorText`.
public struct HubError: Error, Sendable, Hashable, CustomStringConvertible {
    /// What went wrong.
    public let code: HubErrorCode
    /// The HTTP status, when an answer came.
    public let status: Int?
    /// The hub's English message, or HubKit's.
    public let message: String
    /// The module that failed, on `upstream`.
    public let module: String?
    /// Why it failed, on `upstream` (e.g. `not_deployed`).
    public let reason: String?
    /// Seconds to wait, on `rate_limited` (the `Retry-After` header).
    public let retryAfter: Int?
    /// Every other key of the error body besides `error` and `message`.
    public let details: [String: JSONValue]

    public init(code: HubErrorCode, status: Int? = nil, message: String = "", module: String? = nil,
                reason: String? = nil, retryAfter: Int? = nil, details: [String: JSONValue] = [:]) {
        self.code = code
        self.status = status
        self.message = message
        self.module = module
        self.reason = reason
        self.retryAfter = retryAfter
        self.details = details
    }

    /// The hub did not answer, or not with its JSON.
    public static func unreachable(status: Int? = nil, _ message: String = "the hub is unreachable") -> HubError {
        HubError(code: .unreachable, status: status, message: message)
    }

    /// The device has no network.
    public static let offline = HubError(code: .offline, message: "the device is offline")

    /// The answer did not have the expected shape.
    public static func badAnswer(status: Int?, _ message: String) -> HubError {
        HubError(code: .badAnswer, status: status, message: message)
    }

    /// True when the caller should sign in again.
    public var needsSignIn: Bool { code == .noSession }
    /// True when the caller should step up and repeat the request.
    public var needsStepUp: Bool { code == .stepUpRequired }
    /// True for the hub (or the network) not answering: the app's offline and unreachable states.
    public var isConnectivity: Bool { code == .offline || code == .unreachable }
    /// A row's page answered 404 (`{"error":"gone"}` or the hub's `not_found`): the row is gone for the person.
    public var isGone: Bool { status == 404 || code == .other("gone") }
    /// The module's sentence for the person when it refused a tab action (`action_refused`) or a form
    /// (`form_refused`): show it as plain text. Nil for any other error.
    public var refusal: String? {
        (code == .actionRefused || code == .formRefused) && !message.isEmpty ? message : nil
    }

    /// The form field a module's refusal of a form names (`form_refused` with `field`), nil otherwise.
    public var refusalField: String? {
        guard code == .formRefused, let field = details["field"]?.stringValue, !field.isEmpty else { return nil }
        return field
    }

    /// The module's code of a refused form (`form_refused` with `code`, e.g. `key_expired`), nil otherwise.
    public var refusalCode: String? {
        guard code == .formRefused, let c = details["code"]?.stringValue, !c.isEmpty else { return nil }
        return c
    }

    /// A refusal the public demo gives for what it does not have (`refusalCode` `demo`): the app shows a calm, final
    /// state with a single «Got it», never a retry.
    public var isDemoRefusal: Bool { refusalCode == Self.demoRefusalCode }

    /// The `code` of a demo's refusal.
    public static let demoRefusalCode = "demo"

    public var description: String {
        var s = "HubError(\(code.wire)"
        if let status { s += ", \(status)" }
        if !message.isEmpty { s += ": \(message)" }
        return s + ")"
    }
}

extension HubError {
    /// Maps a URLSession failure: no network is `offline`; any other failure to reach the hub is `unreachable`.
    /// A cancellation is passed on as `CancellationError`.
    static func from(transport error: Error) -> Error {
        if error is CancellationError { return error }
        guard let u = error as? URLError else { return HubError.unreachable(error.localizedDescription) }
        switch u.code {
        case .cancelled:
            return CancellationError()
        case .notConnectedToInternet, .dataNotAllowed, .internationalRoamingOff, .callIsActive:
            return HubError.offline
        default:
            return HubError.unreachable("\(u.code.rawValue): \(u.localizedDescription)")
        }
    }
}
