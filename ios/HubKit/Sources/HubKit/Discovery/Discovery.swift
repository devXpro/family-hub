import Foundation

/// `GET /.well-known/family-hub`: the hub's public description for its app (NATIVE.md "Discovery").
public struct DiscoveryDocument: Sendable, Hashable, Codable {
    /// The gatekeeper's part.
    public struct Gatekeeper: Sendable, Hashable, Codable {
        /// The level of the native contract; grows only on a change that breaks an existing app.
        public var nativeLevel: Int
        /// The origin the app talks to and writes into `clientDataJSON`.
        public var publicURL: String
        /// The WebAuthn RP ID.
        public var rpID: String
        /// The header every write sends with `1`.
        public var csrfHeader: String
        /// "Session".
        public var sessionScheme: String
        /// The native session transport is on: without it the app is not allowed here.
        public var nativeSessions: Bool
        /// "Connect a device" is on.
        public var deviceLinks: Bool
        /// "Restore access" is on.
        public var recovery: Bool
        /// "Connect the app" through the hub's own page in a system sheet is on (`app_connect`); a missing key is off.
        public var appConnect: Bool
        /// The exchange of app connect needs an App Attest attestation (`app_attest`); a missing key is off.
        public var appAttest: Bool

        enum CodingKeys: String, CodingKey {
            case recovery
            case nativeLevel = "native_level"
            case publicURL = "public_url"
            case rpID = "rp_id"
            case csrfHeader = "csrf_header"
            case sessionScheme = "session_scheme"
            case nativeSessions = "native_sessions"
            case deviceLinks = "device_links"
            case appConnect = "app_connect"
            case appAttest = "app_attest"
        }

        public init(nativeLevel: Int, publicURL: String, rpID: String, csrfHeader: String,
                    sessionScheme: String = "Session", nativeSessions: Bool, deviceLinks: Bool, recovery: Bool, appConnect: Bool = false,
                    appAttest: Bool = false) {
            self.nativeLevel = nativeLevel
            self.publicURL = publicURL
            self.rpID = rpID
            self.csrfHeader = csrfHeader
            self.sessionScheme = sessionScheme
            self.nativeSessions = nativeSessions
            self.deviceLinks = deviceLinks
            self.recovery = recovery
            self.appConnect = appConnect
            self.appAttest = appAttest
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            nativeLevel = try c.decode(Int.self, forKey: .nativeLevel)
            publicURL = try c.decode(String.self, forKey: .publicURL)
            rpID = try c.decode(String.self, forKey: .rpID)
            csrfHeader = try c.decode(String.self, forKey: .csrfHeader)
            sessionScheme = try c.decode(String.self, forKey: .sessionScheme)
            nativeSessions = try c.decodeIfPresent(Bool.self, forKey: .nativeSessions) ?? false
            deviceLinks = try c.decodeIfPresent(Bool.self, forKey: .deviceLinks) ?? false
            recovery = try c.decodeIfPresent(Bool.self, forKey: .recovery) ?? false
            appConnect = try c.decodeIfPresent(Bool.self, forKey: .appConnect) ?? false
            appAttest = try c.decodeIfPresent(Bool.self, forKey: .appAttest) ?? false
        }
    }

    /// The app-link settings, or nil when the operator set none.
    public struct AppLinks: Sendable, Hashable, Codable {
        /// The custom scheme, without `://`.
        public var scheme: String?
        public var appStoreURL: String?

        enum CodingKeys: String, CodingKey {
            case scheme
            case appStoreURL = "app_store_url"
        }

        public init(scheme: String?, appStoreURL: String?) {
            self.scheme = scheme
            self.appStoreURL = appStoreURL
        }
    }

    /// The product's name, "Family Hub".
    public var name: String
    /// The server's release: shown, never compared.
    public var version: String
    /// The level of the hub's own API for apps; grows only on a change that breaks an existing app.
    public var apiLevel: Int
    public var gatekeeper: Gatekeeper
    public var app: AppLinks?
    /// The hub sends pushes (docs/PUSH.md): offer notifications and calls only then. A missing key is false.
    public var push: Bool
    /// The hub takes an Apple Watch's own alert token and sends its alerts to the watch too (hub v1.9.0 and later). A
    /// missing key is false: an older hub refuses a `watchos` device's `alert_token`, so the app never sends it one.
    public var watchAlerts: Bool
    /// The hub keeps a per-person pin for each module tab (`GET /api/me/tabs`, `PUT /api/me/tabs/{module}`) and the
    /// tab bar shows the pinned ones only. A missing key is false: an older hub, whose app shows every module's tab.
    public var tabPins: Bool
    /// The hub takes device keys and sends confirmations (docs/PUSH.md, "Device keys", "Confirmations"). A missing
    /// key is false: an older hub silently ignores `keys`, so the app sends them only when this says so.
    public var confirm: Bool
    /// The hub serves rows' own pages (`GET …/tab/page`): rows with `page` open one. A missing key is false.
    public var tabPages: Bool
    /// The form field types this hub validates (`textarea`, `emoji`, `choice`, `people`); empty from an older hub.
    public var formFields: [String]
    /// The hub serves the live viewer's WebSocket (docs/CONTRACT.md, "Live sessions", hub v1.18.0): a push's `live`, a
    /// tab's `live` action and `TabActionResult.live` open the native viewer. A missing key is false: the app opens the
    /// module's tab instead.
    public var live: Bool
    /// «Screen = one frame» (hub v1.24.0; a missing key is false, and the app keeps its older flow for that part):
    /// `ETag` / `If-None-Match` → 304 on the tab, a page and a form, and the revs in answers.
    public var tabETag: Bool
    /// `GET …/tab/pages`: the pages of up to 20 rows in one read.
    public var tabPagesBatch: Bool
    /// `page=1` on an action or a form attaches the row's page to the answer.
    public var tabActionPage: Bool

    enum CodingKeys: String, CodingKey {
        case name, version, gatekeeper, app, push, confirm, live
        case tabETag = "tab_etag"
        case tabPagesBatch = "tab_pages_batch"
        case tabActionPage = "tab_action_page"
        case tabPages = "tab_pages"
        case formFields = "form_fields"
        case apiLevel = "api_level"
        case watchAlerts = "watch_alerts"
        case tabPins = "tab_pins"
    }

    public init(name: String, version: String, apiLevel: Int, gatekeeper: Gatekeeper, app: AppLinks? = nil,
                push: Bool = false, watchAlerts: Bool = false, tabPins: Bool = false, confirm: Bool = false,
                tabPages: Bool = false, formFields: [String] = [], live: Bool = false, tabETag: Bool = false,
                tabPagesBatch: Bool = false, tabActionPage: Bool = false) {
        self.tabETag = tabETag
        self.tabPagesBatch = tabPagesBatch
        self.tabActionPage = tabActionPage
        self.name = name
        self.version = version
        self.apiLevel = apiLevel
        self.gatekeeper = gatekeeper
        self.app = app
        self.push = push
        self.watchAlerts = watchAlerts
        self.tabPins = tabPins
        self.confirm = confirm
        self.tabPages = tabPages
        self.formFields = formFields
        self.live = live
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        version = try c.decode(String.self, forKey: .version)
        apiLevel = try c.decode(Int.self, forKey: .apiLevel)
        gatekeeper = try c.decode(Gatekeeper.self, forKey: .gatekeeper)
        app = try c.decodeIfPresent(AppLinks.self, forKey: .app)
        push = try c.decodeIfPresent(Bool.self, forKey: .push) ?? false
        watchAlerts = try c.decodeIfPresent(Bool.self, forKey: .watchAlerts) ?? false
        tabPins = try c.decodeIfPresent(Bool.self, forKey: .tabPins) ?? false
        confirm = try c.decodeIfPresent(Bool.self, forKey: .confirm) ?? false
        tabPages = try c.decodeIfPresent(Bool.self, forKey: .tabPages) ?? false
        formFields = (try? c.decodeIfPresent([String].self, forKey: .formFields)) ?? []
        live = try c.decodeIfPresent(Bool.self, forKey: .live) ?? false
        tabETag = (try? c.decodeIfPresent(Bool.self, forKey: .tabETag)) ?? nil ?? false
        tabPagesBatch = (try? c.decodeIfPresent(Bool.self, forKey: .tabPagesBatch)) ?? nil ?? false
        tabActionPage = (try? c.decodeIfPresent(Bool.self, forKey: .tabActionPage)) ?? nil ?? false
    }

    /// The hub's origin (`gatekeeper.public_url`), nil when it is not an https origin.
    public var origin: HubOrigin? { HubOrigin(gatekeeper.publicURL) }
}

/// What the app knows: the API and native levels it was built for.
public struct DiscoveryRequirements: Sendable, Hashable {
    /// The lowest `api_level` the app works with.
    public var minAPILevel: Int
    /// The highest `api_level` the app knows.
    public var maxAPILevel: Int
    /// The lowest `gatekeeper.native_level` the app works with.
    public var minNativeLevel: Int
    /// The highest `gatekeeper.native_level` the app knows.
    public var maxNativeLevel: Int

    public init(minAPILevel: Int = 1, maxAPILevel: Int = 1, minNativeLevel: Int = 1, maxNativeLevel: Int = 1) {
        self.minAPILevel = minAPILevel
        self.maxAPILevel = maxAPILevel
        self.minNativeLevel = minNativeLevel
        self.maxNativeLevel = maxNativeLevel
    }

    /// This HubKit: API level 1, native level 1.
    public static let current = DiscoveryRequirements()
}

/// What a fetch of the discovery document found, before any decision.
public enum DiscoveryFetch: Sendable, Hashable {
    /// The document, decoded.
    case document(DiscoveryDocument)
    /// `404`: a hub from before the app existed.
    case missing
    /// An answer that is not a discovery document: not JSON, or JSON of another shape.
    case notAHub
}

/// The app's decision about a hub, from its discovery document (NATIVE.md "Discovery").
public enum DiscoveryVerdict: Sendable, Hashable {
    /// Go on: sign in or redeem the link.
    case ok(DiscoveryDocument)
    /// The hub is older than the app: no document (`404`), or a level below the app's minimum.
    case hubTooOld(DiscoveryDocument?)
    /// The app is older than the hub: a level above the highest the app knows (the hub made a change that breaks
    /// this app). The app sends the person to the App Store (`app.app_store_url`).
    case appTooOld(DiscoveryDocument)
    /// The hub does not let native apps in (`native_sessions` false).
    case notAllowed(DiscoveryDocument)
    /// The document's `public_url` is not the origin the link came from: refused.
    case originMismatch(expected: HubOrigin, found: String)
    /// Not a Family Hub: the answer is not a discovery document, or an unusable one (no https `public_url`, another
    /// session scheme, no CSRF header name, an `rp_id` that is neither the hub's host nor a parent domain of it).
    case notAHub

    /// The document, for the verdicts that have one.
    public var document: DiscoveryDocument? {
        switch self {
        case .ok(let d), .appTooOld(let d), .notAllowed(let d): d
        case .hubTooOld(let d): d
        case .originMismatch, .notAHub: nil
        }
    }
}

/// The discovery check: the fetch (no session, no cookies) and the decision.
public enum Discovery {
    /// The document's path.
    public static let path = "/.well-known/family-hub"

    /// Decides about a fetched document, for a hub reached through `linkOrigin` (the origin of the link, QR code or
    /// saved hub the app came from). The order: not a hub; origin mismatch; hub too old; app too old; not allowed.
    /// A hub too old and too new at once (a level below and another above) counts as too old.
    public static func verdict(for fetch: DiscoveryFetch, linkOrigin: HubOrigin,
                               requirements: DiscoveryRequirements = .current) -> DiscoveryVerdict {
        let doc: DiscoveryDocument
        switch fetch {
        case .missing: return .hubTooOld(nil)
        case .notAHub: return .notAHub
        case .document(let d): doc = d
        }
        let gk = doc.gatekeeper
        // The RP ID must be the hub's own host or a parent domain of it: a hub cannot name another site's domain.
        guard let origin = doc.origin, gk.sessionScheme == "Session", isHeaderName(gk.csrfHeader),
              origin.allows(rpID: gk.rpID)
        else { return .notAHub }
        guard origin == linkOrigin else { return .originMismatch(expected: linkOrigin, found: gk.publicURL) }
        if doc.apiLevel < requirements.minAPILevel || gk.nativeLevel < requirements.minNativeLevel {
            return .hubTooOld(doc)
        }
        if doc.apiLevel > requirements.maxAPILevel || gk.nativeLevel > requirements.maxNativeLevel {
            return .appTooOld(doc)
        }
        if !gk.nativeSessions { return .notAllowed(doc) }
        return .ok(doc)
    }

    /// Fetches `<origin>/.well-known/family-hub`. A 404 is `.missing`; a 2xx that is not a decodable JSON document is
    /// `.notAHub`; no answer, a proxy's page or any other status throws `HubError` (`offline`, `unreachable`).
    public static func fetch(origin: HubOrigin, identity: ClientIdentity,
                             configuration: URLSessionConfiguration = .ephemeral) async throws -> DiscoveryFetch {
        let session = HubTransport.makeSession(configuration)
        defer { session.finishTasksAndInvalidate() }
        var req = URLRequest(url: origin.url.appendingPathComponent(".well-known/family-hub"))
        req.httpMethod = "GET"
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        req.setValue(identity.userAgent, forHTTPHeaderField: "User-Agent")
        let (data, response) = try await HubTransport.send(req, session: session)
        if response.statusCode == 404 { return .missing }
        guard (200..<300).contains(response.statusCode) else {
            throw HubTransport.error(data: data, response: response)
        }
        guard HubTransport.isJSON(response),
              let doc = try? HubJSON.decoder().decode(DiscoveryDocument.self, from: data)
        else { return .notAHub }
        return .document(doc)
    }

    /// Fetches and decides in one step.
    public static func check(linkOrigin: HubOrigin, identity: ClientIdentity,
                             requirements: DiscoveryRequirements = .current,
                             configuration: URLSessionConfiguration = .ephemeral) async throws -> DiscoveryVerdict {
        let f = try await fetch(origin: linkOrigin, identity: identity, configuration: configuration)
        return verdict(for: f, linkOrigin: linkOrigin, requirements: requirements)
    }

    /// An HTTP header name (RFC 9110 token).
    static func isHeaderName(_ s: String) -> Bool {
        !s.isEmpty && s.utf8.count <= 64 && s.unicodeScalars.allSatisfy { u in
            CharacterSet.alphanumerics.contains(u) && u.isASCII || "!#$%&'*+-.^_`|~".unicodeScalars.contains(u)
        }
    }
}
