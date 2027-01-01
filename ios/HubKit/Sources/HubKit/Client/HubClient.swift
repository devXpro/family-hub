import Foundation

/// The client of one hub: JSON over HTTPS to the hub's `public_url`, authenticated with `Authorization: Session
/// <token>`, with no cookies at all (NATIVE.md "Native session transport").
///
/// - Every write (`POST`, `PUT`, `PATCH`, `DELETE`) sends `<csrf_header>: 1`; no request sends `Origin`.
/// - Every request sends the app's `User-Agent` (`ClientIdentity`).
/// - The session lives in a `SessionStore` (the Keychain, this device only) under (origin, person id). Sign-in and
///   registration finishes save it, rotations replace it, logout and `no_session` delete it.
/// - Errors are `HubError`. `no_session` and `step_up_required` are passed to the caller, which signs in again or
///   steps up and repeats the request once.
public actor HubClient: HubAPI {
    /// The hub's origin; every path is under it.
    public nonisolated let origin: HubOrigin
    /// The CSRF header's name, from discovery.
    public nonisolated let csrfHeader: String
    /// What the app says in its User-Agent.
    public nonisolated let identity: ClientIdentity
    /// The URLSession configuration in use: cookies and caching off.
    public nonisolated let sessionConfiguration: URLSessionConfiguration

    private let store: any SessionStore
    private let urlSession: URLSession
    private var stored: StoredSession?

    /// A client for the hub at `origin`.
    /// - Parameters:
    ///   - csrfHeader: `gatekeeper.csrf_header` from discovery.
    ///   - personID: the person whose saved session to use (a saved hub's); nil before the first sign-in.
    ///   - configuration: the base URLSession configuration (tests add their URLProtocol); cookies and caching are
    ///     switched off on a copy whatever it says.
    public init(origin: HubOrigin, csrfHeader: String, identity: ClientIdentity, store: any SessionStore,
                personID: String? = nil, configuration: URLSessionConfiguration = .ephemeral) {
        self.origin = origin
        self.csrfHeader = csrfHeader
        self.identity = identity
        self.store = store
        let hardened = HubTransport.hardened(configuration)
        self.sessionConfiguration = hardened
        self.urlSession = HubTransport.makeSession(hardened)
        if let personID {
            self.stored = (try? store.session(origin: origin, personID: personID)) ?? nil
        }
    }

    /// A client for the hub a discovery document describes (its `public_url` and `csrf_header`). Nil when the
    /// document's `public_url` is not an https origin.
    public init?(discovery: DiscoveryDocument, identity: ClientIdentity, store: any SessionStore,
                 personID: String? = nil, configuration: URLSessionConfiguration = .ephemeral) {
        guard let origin = discovery.origin else { return nil }
        self.init(origin: origin, csrfHeader: discovery.gatekeeper.csrfHeader, identity: identity, store: store,
                  personID: personID, configuration: configuration)
    }

    deinit {
        urlSession.finishTasksAndInvalidate()
    }

    // MARK: The session

    public func currentSession() -> StoredSession? { stored }

    public func forgetSession() {
        guard let s = stored else { return }
        stored = nil
        try? store.delete(origin: s.origin, personID: s.personID)
    }

    /// Keeps the session a sign-in or registration handed over, replacing any other person's on this hub.
    private func keep(_ signedIn: SignedIn, status: Int) throws {
        guard let token = signedIn.session, token.kind == .app, SessionToken.isWellFormed(token.token) else {
            throw HubError.badAnswer(status: status, "the sign-in answer has no usable session")
        }
        if let old = stored, old.personID != signedIn.person.id {
            try? store.delete(origin: old.origin, personID: old.personID)
        }
        try replace(with: token, personID: signedIn.person.id, status: status)
    }

    /// Saves a new token for `personID` and uses it from now on.
    private func replace(with token: SessionToken, personID: String, status: Int) throws {
        guard SessionToken.isWellFormed(token.token) else {
            throw HubError.badAnswer(status: status, "the answer has a malformed session token")
        }
        let s = StoredSession(origin: origin, personID: personID, sessionID: token.id, token: token.token,
                              expiresAt: token.expiresAt)
        stored = s
        try store.save(s)
    }

    // MARK: Requests

    /// An empty JSON object, the body of a write that sends none.
    struct Empty: Codable, Sendable {}

    /// Builds the request for `method path`. Internal for tests.
    func request(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil,
                 authenticated: Bool = true, ifNoneMatch rev: String? = nil) -> URLRequest {
        var c = URLComponents()
        c.scheme = "https"
        c.host = origin.host
        c.port = origin.port
        c.percentEncodedPath = path
        if !query.isEmpty { c.queryItems = query }
        var r = URLRequest(url: c.url!)
        r.httpMethod = method
        r.setValue("application/json", forHTTPHeaderField: "Accept")
        r.setValue(identity.userAgent, forHTTPHeaderField: "User-Agent")
        if method != "GET" && method != "HEAD" {
            r.setValue("1", forHTTPHeaderField: csrfHeader)
            if let body {
                r.setValue("application/json", forHTTPHeaderField: "Content-Type")
                r.httpBody = body
            }
        }
        if authenticated, let s = stored {
            r.setValue("Session \(s.token)", forHTTPHeaderField: "Authorization")
        }
        if let rev {
            // The answers are `no-store`: there is no cache entry, so the 304 reaches the app.
            r.setValue(Revision.header(rev), forHTTPHeaderField: "If-None-Match")
            r.cachePolicy = .reloadIgnoringLocalCacheData
        }
        return r
    }

    /// Sends a request and returns the answer of a 2xx; anything else throws `HubError`. A `no_session` answer to a
    /// request that carried the current token drops it.
    private func send(_ method: String, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil,
                      authenticated: Bool = true, ifNoneMatch rev: String? = nil) async throws
        -> (Data, HTTPURLResponse) {
        var payload: Data?
        if let body {
            payload = try HubJSON.encoder().encode(body)
        } else if method == "POST" || method == "PUT" || method == "PATCH" {
            payload = Data("{}".utf8)
        }
        let req = request(method, path, query: query, body: payload, authenticated: authenticated, ifNoneMatch: rev)
        let used = authenticated ? stored?.token : nil
        let (data, response) = try await HubTransport.send(req, session: urlSession)
        guard (200..<300).contains(response.statusCode) || rev != nil && response.statusCode == 304 else {
            let err = HubTransport.error(data: data, response: response)
            if err.code == .noSession, let used, stored?.token == used {
                forgetSession()
            }
            throw err
        }
        return (data, response)
    }

    /// A call that answers JSON of type `T`.
    private func call<T: Decodable>(_ type: T.Type, _ method: String, _ path: String, query: [URLQueryItem] = [],
                                    body: (any Encodable)? = nil, authenticated: Bool = true) async throws -> T {
        let (data, response) = try await send(method, path, query: query, body: body, authenticated: authenticated)
        return try decode(type, data, response)
    }

    /// A read with the rev the app holds: `same` for a 304, else the document and the rev of its `ETag`.
    private func revised<T: Decodable & Sendable>(_ type: T.Type, _ path: String, query: [URLQueryItem], rev: String?)
        async throws -> Revised<T> {
        let (data, response) = try await send("GET", path, query: query, ifNoneMatch: rev)
        let tag = Revision.from(etag: response.value(forHTTPHeaderField: "ETag"))
        if response.statusCode == 304 {
            // A 304 names the rev asked for; one that names none is the same answer.
            return .same(rev: tag ?? rev ?? "")
        }
        return .fresh(try decode(type, data, response), rev: tag)
    }

    /// A call whose answer carries nothing the caller needs (`204`, or a body that is ignored).
    private func perform(_ method: String, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil,
                         authenticated: Bool = true) async throws {
        _ = try await send(method, path, query: query, body: body, authenticated: authenticated)
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data, _ response: HTTPURLResponse) throws -> T {
        guard response.statusCode != 204, HubTransport.isJSON(response) else {
            throw HubError.unreachable(status: response.statusCode, "the hub answered without JSON")
        }
        do {
            return try HubJSON.decoder().decode(type, from: data)
        } catch {
            throw HubError.badAnswer(status: response.statusCode, "\(T.self): \(error)")
        }
    }

    /// A list Go may answer as `null`.
    private func list<T: Decodable>(_ type: T.Type, _ path: String, query: [URLQueryItem] = []) async throws -> [T] {
        try await call([T]?.self, "GET", path, query: query) ?? []
    }

    /// The options of a ceremony's begin, as raw JSON.
    private func options(_ path: String, body: (any Encodable)? = nil, authenticated: Bool = true) async throws
        -> WebAuthnOptions {
        let (data, response) = try await send("POST", path, body: body, authenticated: authenticated)
        guard HubTransport.isJSON(response),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let opts = obj["options"], JSONSerialization.isValidJSONObject(opts),
              let raw = try? JSONSerialization.data(withJSONObject: opts, options: [.withoutEscapingSlashes])
        else { throw HubError.badAnswer(status: response.statusCode, "a begin without options") }
        return WebAuthnOptions(json: raw)
    }

    /// One path segment, percent-encoded (an id from the API).
    static func seg(_ s: String) -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/;?#%")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? s
    }

    private func auditQuery(before: String?, limit: Int) -> [URLQueryItem] {
        var q: [URLQueryItem] = []
        if let before, !before.isEmpty { q.append(URLQueryItem(name: "before", value: before)) }
        q.append(URLQueryItem(name: "limit", value: String(limit)))
        return q
    }

    /// The finish body with a credential as raw JSON.
    private struct FinishBody: Encodable {
        let credential: Data
        let transport: String?
        let name: String?

        enum CodingKeys: String, CodingKey {
            case credential, name
            case transport = "session_transport"
        }

        func encode(to encoder: Encoder) throws {
            var c = encoder.container(keyedBy: CodingKeys.self)
            let raw = try JSONDecoder().decode(JSONValue.self, from: credential)
            try c.encode(raw, forKey: .credential)
            try c.encodeIfPresent(transport, forKey: .transport)
            try c.encodeIfPresent(name, forKey: .name)
        }
    }

    // MARK: Discovery

    public func discovery() async throws -> DiscoveryFetch {
        try await Discovery.fetch(origin: origin, identity: identity, configuration: sessionConfiguration)
    }

    // MARK: Auth

    public func tokenInfo(token: String) async throws -> TokenInfo {
        try await call(TokenInfo.self, "POST", "/api/auth/token", body: ["token": token], authenticated: false)
    }

    public func exchangeAppConnect(code: String, verifier: String, attestation: AppAttestation?) async throws
        -> AppConnectToken {
        var body = ["code": code, "verifier": verifier]
        if let attestation {
            body["key_id"] = attestation.wireKeyID
            body["attestation"] = attestation.wireObject
        }
        return AppConnectToken(try await call(AppConnectToken.Wire.self, "POST", "/api/auth/app-connect/token",
                                              body: body, authenticated: false))
    }

    public func registerBegin(token: String, name: String?, accountName: String?) async throws -> WebAuthnOptions {
        var body = ["token": token]
        if let name { body["name"] = name }
        if let accountName { body["account_name"] = accountName }
        return try await options("/api/auth/register/begin", body: body, authenticated: false)
    }

    public func registerFinish(credential: Data) async throws -> SignedIn {
        try await finishSignIn("/api/auth/register/finish", credential: credential)
    }

    public func loginBegin() async throws -> WebAuthnOptions {
        try await options("/api/auth/login/begin", authenticated: false)
    }

    public func loginFinish(credential: Data) async throws -> SignedIn {
        try await finishSignIn("/api/auth/login/finish", credential: credential)
    }

    private func finishSignIn(_ path: String, credential: Data) async throws -> SignedIn {
        let body = FinishBody(credential: credential, transport: "header", name: nil)
        let (data, response) = try await send("POST", path, body: body, authenticated: false)
        let signedIn = try decode(SignedIn.self, data, response)
        try keep(signedIn, status: response.statusCode)
        return signedIn
    }

    public func stepUpBegin() async throws -> WebAuthnOptions {
        try await options("/api/auth/stepup/begin")
    }

    public func stepUpFinish(credential: Data) async throws -> StepUp {
        try await call(StepUp.self, "POST", "/api/auth/stepup/finish",
                       body: FinishBody(credential: credential, transport: nil, name: nil))
    }

    public func logout() async throws {
        defer { forgetSession() }
        guard stored != nil else { return }
        try await perform("POST", "/api/auth/logout")
    }

    // MARK: Me

    public func me() async throws -> Me {
        try await call(Me.self, "GET", "/api/me")
    }

    public func acknowledgeRecoveryNotice() async throws {
        try await perform("DELETE", "/api/me/recovery-notice")
    }

    public func passkeys() async throws -> [Passkey] {
        try await list(Passkey.self, "/api/me/passkeys")
    }

    public func passkeyBegin() async throws -> WebAuthnOptions {
        try await options("/api/me/passkeys/begin")
    }

    public func passkeyFinish(credential: Data, name: String?) async throws -> Passkey {
        try await call(Passkey.self, "POST", "/api/me/passkeys/finish",
                       body: FinishBody(credential: credential, transport: nil, name: name))
    }

    public func renamePasskey(id: String, name: String) async throws -> Passkey {
        try await call(Passkey.self, "PATCH", "/api/me/passkeys/\(Self.seg(id))", body: ["name": name])
    }

    public func deletePasskey(id: String) async throws {
        try await rotate("DELETE", "/api/me/passkeys/\(Self.seg(id))")
    }

    public func revokeOtherSessions() async throws {
        try await rotate("POST", "/api/me/sessions/revoke")
    }

    /// A rotation: the hub ends every session of the person and answers this device's new one.
    private func rotate(_ method: String, _ path: String) async throws {
        guard let person = stored?.personID else {
            throw HubError(code: .noSession, message: "no session on this device")
        }
        let (data, response) = try await send(method, path)
        guard response.statusCode != 204 else { return }
        let rotated = try decode(RotatedSession.self, data, response)
        try replace(with: rotated.session, personID: person, status: response.statusCode)
    }

    public func sessions() async throws -> [SessionInfo] {
        try await list(SessionInfo.self, "/api/me/sessions")
    }

    public func deleteSession(id: String) async throws {
        try await perform("DELETE", "/api/me/sessions/\(Self.seg(id))")
        if stored?.sessionID == id { forgetSession() }
    }

    public func deviceLinks() async throws -> [DeviceLink] {
        try await list(DeviceLink.self, "/api/me/device-links")
    }

    public func createDeviceLink() async throws -> CreatedLink {
        try await call(CreatedLink.self, "POST", "/api/me/device-links")
    }

    public func deleteDeviceLink(id: String) async throws {
        try await perform("DELETE", "/api/me/device-links/\(Self.seg(id))")
    }

    // MARK: Account

    public func account() async throws -> Account {
        try await call(Account.self, "GET", "/api/account")
    }

    public func deleteAccount(confirm: String) async throws {
        try await perform("DELETE", "/api/account", body: ["confirm": confirm])
        forgetSession()
    }

    public func deleteMe(confirm: String) async throws {
        try await perform("DELETE", "/api/me", body: ["confirm": confirm])
        forgetSession()
    }

    public func createInvite(_ request: InviteRequest) async throws -> CreatedLink {
        try await call(CreatedLink.self, "POST", "/api/account/invites", body: request)
    }

    public func deleteInvite(id: String) async throws {
        try await perform("DELETE", "/api/account/invites/\(Self.seg(id))")
    }

    public func removeMember(id: String) async throws {
        try await perform("DELETE", "/api/account/members/\(Self.seg(id))")
    }

    public func createMemberRecovery(personID: String) async throws -> CreatedRecoveryLink {
        try await call(CreatedRecoveryLink.self, "POST", "/api/account/members/\(Self.seg(personID))/recovery")
    }

    public func deleteMemberRecovery(personID: String) async throws {
        try await perform("DELETE", "/api/account/members/\(Self.seg(personID))/recovery")
    }

    public func connections() async throws -> [Connection] {
        try await list(Connection.self, "/api/account/connections")
    }

    public func revokeConnection(id: String) async throws {
        try await perform("DELETE", "/api/account/connections/\(Self.seg(id))")
    }

    public func accountAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        try await audit("/api/account/audit", before: before, limit: limit)
    }

    /// The audit APIs answer a list, or an object holding one (`entries` or `items`), as the web accepts.
    private func audit(_ path: String, before: String?, limit: Int) async throws -> [AuditEntry] {
        let (data, response) = try await send("GET", path, query: auditQuery(before: before, limit: limit))
        do {
            return try decode([AuditEntry]?.self, data, response) ?? []
        } catch let e as HubError where e.code == .unreachable {
            throw e
        } catch {
            // Not a list: an object holding one.
        }
        struct Wrapped: Decodable {
            let entries: [AuditEntry]?
            let items: [AuditEntry]?
        }
        let w = try decode(Wrapped.self, data, response)
        return w.entries ?? w.items ?? []
    }

    // MARK: The family's modules

    public func setModuleEnabled(id: String, enabled: Bool) async throws {
        try await perform("POST", "/api/account/modules/\(Self.seg(id))/\(enabled ? "enable" : "disable")")
    }

    public func setModuleAccess(id: String, access: ModuleAccess) async throws -> ModuleAccess {
        try await call(ModuleAccess.self, "PUT", "/api/account/modules/\(Self.seg(id))/access", body: access)
    }

    public func setup(moduleID: String) async throws -> SetupState {
        try await call(SetupState.self, "GET", "/api/account/modules/\(Self.seg(moduleID))/setup")
    }

    public func putSetup(moduleID: String, values: [String: String]) async throws -> SetupState {
        try await call(SetupState.self, "PUT", "/api/account/modules/\(Self.seg(moduleID))/setup",
                       body: ["values": values])
    }

    public func moduleStatus(id: String) async throws -> ModuleStatus {
        try await call(ModuleStatus.self, "GET", "/api/account/modules/\(Self.seg(id))/status")
    }

    public func moduleIcons() async throws -> [String: String] {
        try await call([String: String]?.self, "GET", "/api/account/icons") ?? [:]
    }

    public func moduleIcon(id: String, hash: String) async throws -> Data {
        let (data, response) = try await send("GET", "/api/account/icons/\(Self.seg(id))",
                                              query: [URLQueryItem(name: "v", value: hash)])
        let type = (response.value(forHTTPHeaderField: "Content-Type") ?? "").lowercased()
        guard type.hasPrefix("image/png") else {
            throw HubError.badAnswer(status: response.statusCode, "an icon that is not image/png")
        }
        return data
    }

    // MARK: Devices and switches

    public func registerDevice(id: String, _ registration: DeviceRegistration) async throws -> DeviceRegistered {
        try await call(DeviceRegistered.self, "PUT", "/api/me/devices/\(Self.seg(id))", body: registration)
    }

    public func devices() async throws -> [PushDevice] {
        struct Wire: Decodable { let devices: [PushDevice]? }
        return try await call(Wire.self, "GET", "/api/me/devices").devices ?? []
    }

    public func setDeviceRing(id: String, ring: Bool) async throws -> PushDevice {
        struct Wire: Decodable { let device: PushDevice }
        return try await call(Wire.self, "PATCH", "/api/me/devices/\(Self.seg(id))", body: ["ring": ring]).device
    }

    public func deleteDevice(id: String) async throws {
        try await perform("DELETE", "/api/me/devices/\(Self.seg(id))")
    }

    public func testDevice(id: String, kind: NotifyKind) async throws -> String {
        struct Wire: Decodable { let id: String }
        return try await call(Wire.self, "POST", "/api/me/devices/\(Self.seg(id))/test", body: ["kind": kind]).id
    }

    public func notifySettings() async throws -> NotifySettings {
        try await call(NotifySettings.self, "GET", "/api/me/notify")
    }

    public func setNotify(moduleID: String, alert: Bool?, call: Bool?, confirm: Bool?) async throws {
        var body: [String: Bool] = [:]
        if let alert { body["alert"] = alert }
        if let call { body["call"] = call }
        if let confirm { body["confirm"] = confirm }
        try await perform("PUT", "/api/me/notify/\(Self.seg(moduleID))", body: body)
    }

    // MARK: Confirmations

    public func pendingConfirms() async throws -> [PendingConfirm] {
        struct Wire: Decodable { let confirms: [PendingConfirm]? }
        return try await call(Wire.self, "GET", "/api/me/confirms").confirms ?? []
    }

    public func confirmDocument(id: String, device: String?) async throws -> ConfirmDocument {
        try await call(ConfirmDocument.self, "GET", "/api/me/confirms/\(Self.seg(id))",
                       query: device.map { [URLQueryItem(name: "device", value: $0)] } ?? [])
    }

    public func denyConfirm(id: String) async throws {
        try await perform("POST", "/api/me/confirms/\(Self.seg(id))", body: ["decision": "denied"])
    }

    // MARK: The bundle

    public func bundle() async throws -> BundleCard {
        try await call(BundleCard.self, "GET", "/api/account/bundle")
    }

    public func setBundle(modules: [String]) async throws -> BundleCard {
        try await call(BundleCard.self, "PUT", "/api/account/bundle", body: ["modules": modules])
    }

    // MARK: Tabs

    public func tabPins() async throws -> [TabPin] {
        struct Wire: Decodable { let modules: [TabPin] }
        return try await call(Wire.self, "GET", "/api/me/tabs").modules
    }

    public func setTabPin(moduleID: String, pinned: Bool) async throws {
        try await perform("PUT", "/api/me/tabs/\(Self.seg(moduleID))", body: ["pinned": pinned])
    }

    public func tab(moduleID: String, language: String) async throws -> TabDocument {
        try await call(TabDocument.self, "GET", "/api/account/modules/\(Self.seg(moduleID))/tab",
                       query: [URLQueryItem(name: "lang", value: language)])
    }

    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest) async throws
        -> TabActionResult {
        try await call(TabActionResult.self, "POST", "/api/account/modules/\(Self.seg(moduleID))/tab/action",
                       query: [URLQueryItem(name: "lang", value: language)], body: request)
    }

    public func tabPage(moduleID: String, language: String, section: String, row: String) async throws -> TabPage {
        try await call(TabPage.self, "GET", "/api/account/modules/\(Self.seg(moduleID))/tab/page",
                       query: [URLQueryItem(name: "lang", value: language),
                               URLQueryItem(name: "section", value: section),
                               URLQueryItem(name: "row", value: row)])
    }

    public func tab(moduleID: String, language: String, rev: String?) async throws -> Revised<TabDocument> {
        try await revised(TabDocument.self, "/api/account/modules/\(Self.seg(moduleID))/tab",
                          query: [URLQueryItem(name: "lang", value: language)], rev: rev)
    }

    public func tabPage(moduleID: String, language: String, section: String, row: String, rev: String?) async throws
        -> Revised<TabPage> {
        try await revised(TabPage.self, "/api/account/modules/\(Self.seg(moduleID))/tab/page",
                          query: [URLQueryItem(name: "lang", value: language),
                                  URLQueryItem(name: "section", value: section),
                                  URLQueryItem(name: "row", value: row)], rev: rev)
    }

    public func tabPages(moduleID: String, language: String, rows: [PageRequest]) async throws -> [PageEntry] {
        guard (1...Self.batchRows).contains(rows.count) else {
            throw HubError(code: .invalid, message: "a batch reads 1 to \(Self.batchRows) rows")
        }
        let query = [URLQueryItem(name: "lang", value: language)] + rows.map { URLQueryItem(name: "row", value: $0.query) }
        let pages = try await call(PageBatch.self, "GET", "/api/account/modules/\(Self.seg(moduleID))/tab/pages",
                                   query: query).pages
        // One entry per row, in the request's order; anything else is a broken answer.
        guard pages.count == rows.count,
              zip(pages, rows).allSatisfy({ $0.section == $1.section && $0.row == $1.row }) else {
            throw HubError.badAnswer(status: 200, "tab/pages: the entries do not match the rows")
        }
        return pages
    }

    /// The most rows one batch read takes.
    public static let batchRows = 20

    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest, page: Bool) async throws
        -> TabActionResult {
        var query = [URLQueryItem(name: "lang", value: language)]
        if page && !request.row.isEmpty { query.append(URLQueryItem(name: "page", value: "1")) }
        return try await call(TabActionResult.self, "POST", "/api/account/modules/\(Self.seg(moduleID))/tab/action",
                              query: query, body: request)
    }

    public func tabExportList(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportList {
        var request = request
        request.ids = nil
        return try await call(TabExportList.self, "POST", "/api/account/modules/\(Self.seg(moduleID))/tab/export",
                              query: [URLQueryItem(name: "lang", value: language)], body: request)
    }

    public func tabExportBundles(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportBundles {
        try await call(TabExportBundles.self, "POST", "/api/account/modules/\(Self.seg(moduleID))/tab/export",
                       query: [URLQueryItem(name: "lang", value: language)], body: request)
    }

    // MARK: Forms

    public func form(moduleID: String, formID: String, language: String, opener: TabActionRequest) async throws
        -> ModuleForm {
        try await call(ModuleForm.self, "GET", "/api/account/modules/\(Self.seg(moduleID))/forms/\(Self.seg(formID))",
                       query: [URLQueryItem(name: "lang", value: language),
                               URLQueryItem(name: "section", value: opener.section),
                               URLQueryItem(name: "row", value: opener.row),
                               URLQueryItem(name: "action", value: opener.action)])
    }

    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest) async throws
        -> TabActionResult {
        try await submitForm(moduleID: moduleID, formID: formID, language: language, request, page: false)
    }

    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest, page: Bool)
        async throws -> TabActionResult {
        var query = [URLQueryItem(name: "lang", value: language)]
        if page && !request.row.isEmpty { query.append(URLQueryItem(name: "page", value: "1")) }
        return try await call(TabActionResult.self, "POST",
                              "/api/account/modules/\(Self.seg(moduleID))/forms/\(Self.seg(formID))",
                              query: query, body: request)
    }

    // MARK: Live sessions

    public func openLive(moduleID: String, session: String) async throws -> any LiveConnection {
        let request = try liveRequest(moduleID: moduleID, session: session)
        let used = stored?.token
        let connection = URLSessionLiveConnection(request: request, configuration: sessionConfiguration)
        do {
            try await connection.open()
        } catch let error as HubError {
            // As every request: a `no_session` to the token in use drops it, and the caller signs in again.
            if error.code == .noSession, let used, stored?.token == used { forgetSession() }
            throw error
        }
        return connection
    }

    /// The viewer's upgrade request: `wss://` to the hub's origin, the session and the User-Agent, no `Origin`. Throws
    /// `invalid` for a module or session id the hub does not make. Internal for tests.
    func liveRequest(moduleID: String, session: String) throws -> URLRequest {
        guard let path = LiveWire.viewerPath(module: moduleID, session: session) else {
            throw HubError(code: .invalid, message: "not a live session of a module")
        }
        var r = request("GET", path)
        var c = URLComponents(url: r.url!, resolvingAgainstBaseURL: false)!
        c.scheme = "wss"
        r.url = c.url
        r.setValue(nil, forHTTPHeaderField: "Accept")
        return r
    }

    // MARK: Superadmin: families

    public func adminAccounts() async throws -> [AdminAccount] {
        try await list(AdminAccount.self, "/api/admin/accounts")
    }

    public func createAdminAccount(name: String, ownerName: String) async throws -> AdminAccountCreated {
        try await call(AdminAccountCreated.self, "POST", "/api/admin/accounts",
                       body: ["name": name, "owner_name": ownerName])
    }

    public func deleteAdminAccount(id: String, confirm: String) async throws {
        try await perform("DELETE", "/api/admin/accounts/\(Self.seg(id))", body: ["confirm": confirm])
    }

    public func createOwnerRecovery(personID: String) async throws -> CreatedRecoveryLink {
        try await call(CreatedRecoveryLink.self, "POST", "/api/admin/owners/\(Self.seg(personID))/recovery")
    }

    public func deleteOwnerRecovery(personID: String) async throws {
        try await perform("DELETE", "/api/admin/owners/\(Self.seg(personID))/recovery")
    }

    public func adminAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        try await audit("/api/admin/audit", before: before, limit: limit)
    }

    // MARK: Superadmin: modules

    public func adminModules() async throws -> [AdminModule] {
        try await list(AdminModule.self, "/api/admin/modules")
    }

    public func keptModules() async throws -> [KeptModule] {
        try await list(KeptModule.self, "/api/admin/modules/kept")
    }

    public func adminWorkers(moduleID: String) async throws -> AdminWorkers {
        try await call(AdminWorkers.self, "GET", "/api/admin/modules/\(Self.seg(moduleID))/workers")
    }

    public func setWorkerLimit(moduleID: String, limit: Int) async throws -> AdminWorkers {
        try await call(AdminWorkers.self, "PUT", "/api/admin/modules/\(Self.seg(moduleID))/workers",
                       body: ["limit": limit])
    }

    public func stopWorker(moduleID: String, id: String) async throws {
        try await perform("POST", "/api/admin/modules/\(Self.seg(moduleID))/workers/\(Self.seg(id))/stop")
    }

    // MARK: Superadmin: «Ресурсы»

    public func resources(history: Bool) async throws -> ServerResources {
        try await call(ServerResources.self, "GET", "/api/admin/resources",
                       query: history ? [URLQueryItem(name: "history", value: "1")] : [])
    }

    public func resourcesDisk() async throws -> DiskUsage {
        try await call(DiskUsage.self, "GET", "/api/admin/resources/disk")
    }

    public func cleanDisk() async throws -> String {
        try await call(CleanStarted.self, "POST", "/api/admin/resources/disk/clean").job
    }

    public func moduleResources(moduleID: String) async throws -> ModuleResources {
        try await call(ModuleResources.self, "GET", "/api/admin/modules/\(Self.seg(moduleID))/resources")
    }

    // MARK: Tunnels

    public func tunnel(_ scope: TunnelScope) async throws -> TunnelState {
        try await call(TunnelState.self, "GET", scope.path)
    }

    public func uploadTunnelProfile(_ scope: TunnelScope, conf: String) async throws -> TunnelState {
        try await call(TunnelState.self, "PUT", scope.path + "/profile", body: ["conf": conf])
    }

    public func removeTunnel(_ scope: TunnelScope) async throws {
        try await perform("DELETE", scope.path)
    }

    public func setTunnelKillSwitch(_ scope: TunnelScope, on: Bool) async throws -> TunnelState {
        try await call(TunnelState.self, "PUT", scope.path + "/settings", body: ["kill_switch": on])
    }

    public func setTunnelModule(_ scope: TunnelScope, moduleID: String, _ update: TunnelModuleUpdate) async throws
        -> TunnelState {
        try await call(TunnelState.self, "PUT", scope.path + "/modules/\(Self.seg(moduleID))", body: update)
    }

    public func checkTunnel(_ scope: TunnelScope) async throws -> TunnelCheck {
        try await call(TunnelCheck.self, "POST", scope.path + "/check")
    }

    public func removeBrokenTunnel(account: String) async throws {
        try await perform("DELETE", "/api/admin/tunnel/families/\(Self.seg(account))")
    }

    public func release(moduleID: String, refresh: Bool) async throws -> ModuleRelease {
        try await call(ModuleRelease.self, "GET", "/api/admin/modules/\(Self.seg(moduleID))/release",
                       query: refresh ? [URLQueryItem(name: "refresh", value: "1")] : [])
    }

    public func plan(_ request: PlanRequest) async throws -> PlanResponse {
        try await call(PlanResponse.self, "POST", "/api/admin/modules/plan", body: request)
    }

    public func deploy(moduleID: String, _ request: DeployRequest) async throws -> Job {
        try await call(Job.self, "POST", "/api/admin/modules/\(Self.seg(moduleID))/deploy", body: request)
    }

    public func rollback(moduleID: String) async throws -> Job {
        try await call(Job.self, "POST", "/api/admin/modules/\(Self.seg(moduleID))/rollback")
    }

    public func start(moduleID: String) async throws -> Job {
        try await call(Job.self, "POST", "/api/admin/modules/\(Self.seg(moduleID))/start")
    }

    public func stop(moduleID: String) async throws -> Job {
        try await call(Job.self, "POST", "/api/admin/modules/\(Self.seg(moduleID))/stop")
    }

    public func removeModule(id: String, data choice: ModuleDataChoice, confirm: String?) async throws -> Job? {
        let body: [String: String]? = confirm.map { ["confirm": $0] }
        let (data, response) = try await send("DELETE", "/api/admin/modules/\(Self.seg(id))",
                                              query: [URLQueryItem(name: "data", value: choice.rawValue)], body: body)
        if response.statusCode == 204 { return nil }
        return try decode(Job.self, data, response)
    }

    public func setSecrets(moduleID: String, values: [String: String]) async throws {
        try await perform("PUT", "/api/admin/modules/\(Self.seg(moduleID))/secrets", body: ["values": values])
    }

    public func setVisibility(moduleID: String, _ visibility: Visibility) async throws -> AdminModule {
        try await call(AdminModule.self, "PUT", "/api/admin/modules/\(Self.seg(moduleID))/visibility",
                       body: visibility)
    }

    public func job(id: String) async throws -> Job {
        try await call(Job.self, "GET", "/api/admin/jobs/\(Self.seg(id))")
    }

    public func allowlist() async throws -> Allowlist {
        try await call(Allowlist.self, "GET", "/api/admin/allowlist")
    }

    public func alerts() async throws -> [ModuleAlert] {
        // `kinds=all`: the resource alerts too (a plain read answers module alerts only, for released apps).
        try await list(ModuleAlert.self, "/api/admin/alerts", query: [URLQueryItem(name: "kinds", value: "all")])
    }

    public func telegramSettings() async throws -> TelegramSettings {
        try await call(TelegramSettings.self, "GET", "/api/admin/alerts/telegram")
    }

    public func updateTelegramSettings(_ update: TelegramUpdate) async throws -> TelegramSettings {
        try await call(TelegramSettings.self, "PUT", "/api/admin/alerts/telegram", body: update)
    }

    public func testTelegram() async throws {
        try await perform("POST", "/api/admin/alerts/telegram/test")
    }
}
