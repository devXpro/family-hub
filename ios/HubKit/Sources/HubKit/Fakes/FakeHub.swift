import Foundation

/// A whole hub in memory, for previews and tests: `HubAPI` with the hub's rules where the app can see them
/// (sessions, the owner and superadmin marks, step-up, single-use links that expire, deployer jobs that move step by
/// step), seeded from the hub web's mocks (`web/src/mocks`), made-up people included. The global states the app must
/// show are switches (`Conditions`).
///
/// Not real: WebAuthn (any credential signs in: the last person signed in, else the first with a passkey), sealed
/// values (any well-formed one sealed to the notebook's key opens), and time-based jobs (1.1 s per step on `now`).
public actor FakeHub: HubAPI {
    /// The global states (IA.md §8) as switches.
    public struct Conditions: Sendable, Hashable {
        /// Every call throws `HubError.offline`.
        public var offline = false
        /// Every call throws `unreachable` (a proxy's 502 page).
        public var unreachable = false
        /// What discovery answers.
        public var discovery: DiscoveryMode = .current
        /// A sign-in is refused with `access_ended`.
        public var accessEnded = false
        /// Every owner or superadmin route answers `forbidden` (a role lost meanwhile).
        public var noAccess = false
        /// Revoking a connection needs a fresh step-up, so `revokeConnection` can answer `step_up_required`.
        public var revokeNeedsStepUp = false
        /// Discovery says `app_connect: true`: the app signs in through the hub's page in a system sheet.
        public var appConnect = false
        /// Discovery says `app_attest: true`: the exchange needs a fake attestation (`FakeAppAttester`), which the
        /// hub checks, and otherwise answers `400 attestation_invalid`.
        public var appAttest = false
        /// The hub sends no pushes: discovery says `push: false`, the device API answers `409 push_off`.
        public var pushOff = false
        /// The hub sends alerts to an Apple Watch's own alert token too (hub v1.9.0): discovery says `watch_alerts`
        /// with `push`. Off, it behaves like v1.8.0: no `watch_alerts`, and a `watchos` device's `alert_token` is
        /// refused with `400 invalid`, in the session's put and in the device's own token update.
        public var watchAlerts = true
        /// Discovery says `watch_alerts` (with `watchAlerts`), yet a `watchos` device's `alert_token` is refused with
        /// `400 invalid` all the same: a hub whose word is wrong.
        public var refusesWatchAlertToken = false
        /// How the hub treats tab pins (hub 1.10): see `TabPinMode`.
        public var tabPins: TabPinMode = .startsOn
        /// The hub takes device keys and sends confirmations (with `push`): discovery says `confirm`. Off, it is an
        /// older hub that ignores `keys`.
        public var confirm = false
        /// The hub serves rows' own pages and validates the new form field types (hub 1.13): discovery says
        /// `tab_pages` and `form_fields`. Off, it is an older hub.
        public var tabPages = true
        /// «Screen = one frame» (hub v1.25.0): revs and 304s, batch pages and the page in answers (discovery
        /// `tab_etag`, `tab_pages_batch`, `tab_action_page`). Off, it is an older hub: the app's own reads.
        public var screenFrames = true
        /// What the batch route answers (`FakeHubFrames`).
        public var batch: BatchFixture = .pages
        /// An action's or a form's answer carries the row's page when asked (`page=1`); off, it carries none, as from
        /// a hub whose page read failed.
        public var actionPage = true
        /// The hub offers self-deletion (gatekeeper v0.10): `GET /api/account` says `self_delete` and `DELETE /api/me`
        /// works. Off, it is an older hub: no field, and the route answers 404.
        public var selfDelete = true
        /// `DELETE /api/me` answers this refusal whatever the account said (another owner left in the meantime).
        public var selfDeleteRefusal: SelfDelete?
        /// The hub offers the «all in one» connector (`GET`/`PUT /api/account/bundle`). Off, it is an older hub: both
        /// routes answer 404.
        public var bundle = true
        /// How long a `PUT /api/account/bundle` takes before it answers (a row waiting for the hub, for screenshots).
        public var bundleDelay: Duration = .zero
        /// The hub serves live sessions' viewers (hub v1.18.0): discovery says `live`. Off, it is an older hub, and the
        /// app opens a module's tab where it would open the viewer.
        public var live = true

        public init(offline: Bool = false, unreachable: Bool = false, discovery: DiscoveryMode = .current,
                    accessEnded: Bool = false, noAccess: Bool = false, revokeNeedsStepUp: Bool = false,
                    appConnect: Bool = false, appAttest: Bool = false, pushOff: Bool = false,
                    watchAlerts: Bool = true, refusesWatchAlertToken: Bool = false,
                    tabPins: TabPinMode = .startsOn, confirm: Bool = false, tabPages: Bool = true,
                    selfDelete: Bool = true, selfDeleteRefusal: SelfDelete? = nil, bundle: Bool = true,
                    bundleDelay: Duration = .zero, live: Bool = true, screenFrames: Bool = true) {
            self.screenFrames = screenFrames
            self.live = live
            self.bundle = bundle
            self.bundleDelay = bundleDelay
            self.selfDelete = selfDelete
            self.selfDeleteRefusal = selfDeleteRefusal
            self.tabPages = tabPages
            self.tabPins = tabPins
            self.confirm = confirm
            self.pushOff = pushOff
            self.watchAlerts = watchAlerts
            self.refusesWatchAlertToken = refusesWatchAlertToken
            self.appConnect = appConnect
            self.appAttest = appAttest
            self.offline = offline
            self.unreachable = unreachable
            self.discovery = discovery
            self.accessEnded = accessEnded
            self.noAccess = noAccess
            self.revokeNeedsStepUp = revokeNeedsStepUp
        }
    }

    /// What the hub does about the per-person pins of module tabs.
    public enum TabPinMode: Sendable, Hashable {
        /// An older hub: no `tab_pins` in discovery, no `pinned` on a tab, `/api/me/tabs` answers 404. Every module's
        /// tab is in the bar.
        case unsupported
        /// A hub with pins where nobody has pinned anything yet: every module's tab starts off, as the real hub's do.
        case startsOff
        /// A hub with pins where each person starts with every tab pinned (what the mock's screens and tests assume,
        /// so the tab bar looks as it did before pins). A pin or an unpin changes it from there.
        case startsOn
    }

    /// What `discovery()` answers.
    public enum DiscoveryMode: Sendable, Hashable {
        /// A hub at API and native level 1 with every native feature on.
        case current
        /// `404`: a hub from before the app ("hub too old").
        case missing
        /// A hub whose API level is this (above 1: "app too old").
        case apiLevel(Int)
        /// A hub with the native transport off ("not allowed").
        case nativeSessionsOff
    }

    /// The hub's origin.
    public nonisolated let origin: HubOrigin
    /// The CSRF header the discovery document names.
    public nonisolated let csrfHeader = "X-Family-Hub"
    /// The current conditions.
    public internal(set) var conditions: Conditions

    var db: State
    private var appConnectGrants: [AppConnectGrant] = []
    let now: @Sendable () -> Date
    private let latency: Duration
    /// An uneven hub: every call has its own delay (`FakeHubUneven`); nil: every call waits `latency`.
    var pace: FakePace?
    /// Hears every call as it starts (`true`) and as its answer leaves (`false`), by name.
    var trace: (@Sendable (_ call: String, _ starts: Bool) -> Void)?

    /// The step-up window.
    static let stepUpWindow: TimeInterval = 5 * 60
    /// How long a mock job step takes.
    static let stepSeconds: TimeInterval = 1.1

    /// - Parameters:
    ///   - scenario: the web mocks' scenario.
    ///   - conditions: the global states.
    ///   - stepUpFresh: start with a fresh step-up (the web mocks start without one).
    ///   - origin: the hub's address.
    ///   - latency: a delay before every answer, for previews that show loading states.
    ///   - now: the clock.
    public init(scenario: Scenario = .default, conditions: Conditions = Conditions(), stepUpFresh: Bool = false,
                origin: HubOrigin = HubOrigin("https://hub.example.org")!, latency: Duration = .zero,
                now: @escaping @Sendable () -> Date = { Date() }) {
        self.origin = origin
        self.conditions = conditions
        self.now = now
        self.latency = latency
        let t = now()
        var s = FakeData.seed(scenario, now: t)
        if s.viewer != nil { s.sessionToken = Self.newToken() }
        if stepUpFresh { s.stepUpUntil = t.addingTimeInterval(Self.stepUpWindow) }
        self.db = s
    }

    // MARK: Switches

    /// Replaces the conditions.
    public func setConditions(_ c: Conditions) { conditions = c }

    /// Sets one condition.
    public func update(_ change: (inout Conditions) -> Void) { change(&conditions) }

    /// Ends the step-up, so the next step-up route answers `step_up_required`.
    public func expireStepUp() { db.stepUpUntil = .distantPast }

    /// Grants a fresh step-up.
    public func grantStepUp() { db.stepUpUntil = now().addingTimeInterval(Self.stepUpWindow) }

    /// Whose key answers the next sign-in (they need one).
    public func nextSignIn(as person: String) { db.lastPerson = person }

    /// Ends the session on the hub's side: the next call answers `no_session`.
    public func endSession() {
        if let id = db.sessionID { db.sessions.removeAll { $0.id == id } }
        db.viewer = nil
        db.sessionID = nil
        db.sessionToken = nil
    }

    /// The scenario the hub was seeded with.
    public var scenario: Scenario { db.scenario }

    // MARK: Gates

    /// Every call passes here first. `call` names it (the function's own name, or `name:id` where the calls for several
    /// modules run side by side), for its delay on an uneven hub and for the trace.
    func gate(_ call: String = #function) async throws {
        let name = String(call.prefix { $0 != "(" })
        trace?(name, true)
        defer { trace?(name, false) }
        if latency > .zero { try await Task.sleep(for: latency) }
        if let pace { try await Task.sleep(for: pace.delay(name)) }
        if conditions.offline { throw HubError.offline }
        if conditions.unreachable { throw HubError.unreachable(status: 502, "the hub answered 502 without JSON") }
    }

    func fail(_ status: Int, _ code: String, _ message: String, module: String? = nil,
                      reason: String? = nil) -> HubError {
        var details: [String: JSONValue] = [:]
        if let module { details["module"] = .string(module) }
        if let reason { details["reason"] = .string(reason) }
        return HubError(code: HubErrorCode(wire: code), status: status, message: message, module: module,
                        reason: reason, details: details)
    }

    /// The rules of a route: a session, the owner and superadmin marks, step-up.
    @discardableResult
    func viewer(owner: Bool = false, superadmin: Bool = false, stepUp: Bool = false) throws -> MPerson {
        guard let id = db.viewer, let v = db.people.first(where: { $0.id == id }) else {
            throw fail(401, "no_session", "no session")
        }
        if superadmin && (!v.superadmin || conditions.noAccess) { throw fail(403, "forbidden", "superadmin only") }
        if owner && (v.role != .owner || conditions.noAccess) { throw fail(403, "forbidden", "owner only") }
        if stepUp && db.stepUpUntil < now() { throw fail(403, "step_up_required", "this needs a fresh passkey") }
        if let i = db.sessions.firstIndex(where: { $0.id == db.sessionID }) { db.sessions[i].lastSeenAt = now() }
        return v
    }

    func audit(_ action: String, account: String? = nil, target: String? = nil,
                       detail: [String: String]? = nil) {
        db.seq += 1
        let id = "b" + String(format: "%023x", db.seq)
        db.audit.insert(MAudit(id: id, at: now(), account: account, actor: db.viewer, action: action, target: target,
                               detail: detail, ip: "203.0.113.7"), at: 0)
    }

    static func newToken() -> String {
        let a = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_")
        return String((0..<43).map { _ in a.randomElement()! })
    }

    static func rand(_ n: Int = 10) -> String {
        let a = Array("abcdefghijklmnopqrstuvwxyz234567")
        return String((0..<n).map { _ in a.randomElement()! })
    }

    func newID(_ prefix: String) -> String { "\(prefix)_\(Self.rand(16))" }

    // MARK: Discovery and the session

    public func discovery() async throws -> DiscoveryFetch {
        try await gate()
        var gk = DiscoveryDocument.Gatekeeper(nativeLevel: 1, publicURL: origin.string, rpID: origin.host,
                                              csrfHeader: csrfHeader, nativeSessions: true, deviceLinks: true,
                                              recovery: true, appConnect: conditions.appConnect,
                                              appAttest: conditions.appAttest)
        var api = 1
        switch conditions.discovery {
        case .current: break
        case .missing: return .missing
        case .apiLevel(let n): api = n
        case .nativeSessionsOff: gk.nativeSessions = false
        }
        return .document(DiscoveryDocument(name: "Family Hub", version: "1.5.0", apiLevel: api, gatekeeper: gk,
                                           app: .init(scheme: "familyhub",
                                                      appStoreURL: "https://apps.apple.com/app/id0000000000"),
                                           push: !conditions.pushOff,
                                           watchAlerts: !conditions.pushOff && conditions.watchAlerts,
                                           tabPins: conditions.tabPins != .unsupported,
                                           confirm: !conditions.pushOff && conditions.confirm,
                                           tabPages: conditions.tabPages,
                                           formFields: conditions.tabPages ? ["textarea", "emoji", "choice", "people"]
                                                                           : [],
                                           live: conditions.live,
                                           tabETag: conditions.screenFrames,
                                           tabPagesBatch: conditions.screenFrames,
                                           tabActionPage: conditions.screenFrames))
    }

    public func currentSession() -> StoredSession? {
        guard let person = db.viewer, let id = db.sessionID, let token = db.sessionToken else { return nil }
        let end = db.sessions.first { $0.id == id }?.expiresAt ?? now().addingTimeInterval(7 * 86400)
        return StoredSession(origin: origin, personID: person, sessionID: id, token: token, expiresAt: end)
    }

    public func forgetSession() {
        db.viewer = nil
        db.sessionID = nil
        db.sessionToken = nil
    }

    /// Opens an app session for `person` and answers it.
    private func openSession(for person: MPerson) -> SessionToken {
        let t = now()
        let s = MSession(id: newID("ses"), person: person.id, kind: .app, client: "Family Hub AI", platform: "iPhone",
                         createdAt: t, lastSeenAt: t, expiresAt: t.addingTimeInterval(7 * 86400))
        db.sessions.append(s)
        db.viewer = person.id
        db.lastPerson = person.id
        db.sessionID = s.id
        let token = Self.newToken()
        db.sessionToken = token
        // A sign-in counts as step-up for 5 minutes.
        db.stepUpUntil = t.addingTimeInterval(Self.stepUpWindow)
        return SessionToken(id: s.id, token: token, kind: .app, expiresAt: s.expiresAt, idleTimeoutSeconds: 43200)
    }

    /// A new session for the same person, as a rotation answers it; every other session ends.
    private func rotate(_ v: MPerson) {
        let old = db.sessions.first { $0.id == db.sessionID }
        db.sessions.removeAll { $0.person == v.id }
        var s = old ?? MSession(id: "", person: v.id, kind: .app, client: "Family Hub AI", platform: "iPhone",
                                createdAt: now(), lastSeenAt: now(), expiresAt: now().addingTimeInterval(7 * 86400))
        s.id = newID("ses")
        db.sessions.append(s)
        db.sessionID = s.id
        db.sessionToken = Self.newToken()
    }

    private func me(_ v: MPerson) -> Me {
        let a = db.accounts.first { $0.id == v.account }
        return Me(person: MePerson(id: v.id, name: v.name, role: v.role, superadmin: v.superadmin),
                  account: AccountRef(id: v.account, name: a?.name ?? ""),
                  stepUpUntil: db.stepUpUntil > now() ? db.stepUpUntil : nil, recoveryNotice: v.notice,
                  pendingRecovery: liveRecovery(for: v).map {
                      PendingRecovery(createdBy: $0.createdBy, expiresAt: $0.expiresAt)
                  })
    }

    // MARK: Auth

    private func liveInvite(_ token: String) -> Int? {
        db.invites.firstIndex { $0.token == token && !$0.used && $0.expiresAt > now() }
    }

    /// The person a device or recovery link belongs to, while its rules still hold.
    private func linkTarget(_ inv: MInvite) -> MPerson? {
        guard let pid = inv.personID, let p = db.people.first(where: { $0.id == pid }), p.account == inv.account
        else { return nil }
        if inv.kind == .recovery {
            guard let by = inv.createdBy, let issuer = db.people.first(where: { $0.id == by }),
                  Self.mayRecover(issuer, p)
            else { return nil }
        }
        return p
    }

    /// core.MayRecover: an owner recovers a member or a co-owner of their account; the superadmin recovers owners.
    static func mayRecover(_ issuer: MPerson, _ target: MPerson) -> Bool {
        guard issuer.id != target.id, !target.superadmin else { return false }
        if issuer.role == .owner && issuer.account == target.account { return true }
        return issuer.superadmin && target.role == .owner
    }

    public func tokenInfo(token: String) async throws -> TokenInfo {
        try await gate()
        guard let i = liveInvite(token) else { throw fail(404, "not_found", "invalid or expired token") }
        let inv = db.invites[i]
        let accountName = inv.account.flatMap { a in db.accounts.first { $0.id == a }?.name }
        switch inv.kind {
        case .device, .recovery:
            guard let p = linkTarget(inv) else { throw fail(404, "not_found", "invalid or expired token") }
            let by = inv.kind == .recovery ? inv.createdBy.flatMap { b in db.people.first { $0.id == b }?.name } : nil
            return TokenInfo(kind: inv.kind, name: p.name, accountName: accountName, issuedBy: by)
        default:
            return TokenInfo(kind: inv.kind, name: inv.name, accountName: accountName)
        }
    }

    /// The grant behind a code (`POST /api/me/app-connect` on the real hub): one use, five minutes.
    private struct AppConnectGrant {
        var id: String
        var code: String
        var challenge: String
        var person: String
        var expiresAt: Date
        var used = false
    }

    /// What the page does after the person approves: makes the grant for `challenge` (43 base64url characters) and
    /// answers its code, for the signed-in person or else `person`. Not a `HubAPI` call: the app never makes it.
    public func issueAppConnectGrant(challenge: String, person: String? = nil) throws -> String {
        guard AppConnectPKCE.isBase64URL(challenge, length: 43...43) else { throw fail(400, "invalid", "bad challenge") }
        guard let id = person ?? db.viewer ?? db.lastPerson ?? db.people.first(where: { $0.role == .owner })?.id,
              let p = db.people.first(where: { $0.id == id })
        else { throw fail(404, "not_found", "no such person") }
        let live = appConnectGrants.filter { $0.person == p.id && !$0.used && $0.expiresAt > now() }
        guard live.count < 5 else { throw fail(409, "conflict", "too many pending connections") }
        let grant = AppConnectGrant(id: newID("grt"), code: Self.newToken(), challenge: challenge, person: p.id,
                                    expiresAt: now().addingTimeInterval(5 * 60))
        appConnectGrants.append(grant)
        audit("auth.app-connect.approve", account: p.account, target: p.id, detail: ["grant": grant.id])
        return grant.code
    }

    /// What the page navigates to after the person approves (`code`) or cancels (`code` nil): the app's callback, with
    /// the page's own origin as `iss` (RFC 9207), percent-encoded, as the real page sends it.
    public nonisolated func appConnectCallback(scheme: String, state: String, code: String?) -> URL {
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        let issuer = origin.string.addingPercentEncoding(withAllowedCharacters: unreserved) ?? origin.string
        let outcome = code.map { "code=\($0)" } ?? "error=cancelled"
        guard let url = URL(string: "\(scheme)://connect?\(outcome)&state=\(state)&iss=\(issuer)") else {
            preconditionFailure("an app connect callback from checked parts")
        }
        return url
    }

    /// The app ID the fake hub names in the audit when it checked an attestation.
    public static let attestedApp = "ABCDE12345.org.example.familyhub"

    /// What the real hub checks, before any code check: a `key_id` of 32 bytes, and an object that is the fake
    /// attester's for that key and for this hub, this code and this verifier. Every failure is the same answer.
    private func checkAttestation(_ attestation: AppAttestation?, code: String, verifier: String) throws {
        let refused = fail(400, "attestation_invalid", "attestation invalid")
        guard let attestation else { throw refused }
        let hash = AppAttest.clientDataHash(publicURL: origin.string, code: code, verifier: verifier)
        guard attestation.object == FakeAppAttester.object(keyID: attestation.keyID, clientDataHash: hash) else {
            throw refused
        }
    }

    public func exchangeAppConnect(code: String, verifier: String, attestation: AppAttestation?) async throws
        -> AppConnectToken {
        try await gate()
        if conditions.appAttest { try checkAttestation(attestation, code: code, verifier: verifier) }
        let unknown = fail(404, "not_found", "not found")
        guard let i = appConnectGrants.firstIndex(where: { $0.code == code && !$0.used && $0.expiresAt > now() }),
              AppConnectPKCE.isBase64URL(verifier, length: 43...43),
              AppConnectPKCE.challenge(for: verifier) == appConnectGrants[i].challenge, // a wrong verifier burns nothing
              let p = db.people.first(where: { $0.id == appConnectGrants[i].person })
        else { throw unknown }
        appConnectGrants[i].used = true
        let t = now()
        let inv = MInvite(id: newID("inv"), token: Self.newToken(), kind: .device, account: p.account, name: p.name,
                          createdAt: t, expiresAt: t.addingTimeInterval(10 * 60), personID: p.id, createdBy: p.id)
        db.invites.append(inv)
        audit("auth.app-connect.exchange", account: p.account, target: p.id,
              detail: ["grant": appConnectGrants[i].id, "invite": inv.id]
                  .merging(conditions.appAttest ? ["attested_app": Self.attestedApp] : [:]) { first, _ in first })
        return AppConnectToken(token: inv.token, expiresAt: inv.expiresAt)
    }

    public func registerBegin(token: String, name: String?, accountName: String?) async throws -> WebAuthnOptions {
        try await gate()
        guard let i = liveInvite(token) else { throw fail(404, "not_found", "invalid or expired token") }
        let inv = db.invites[i]
        let trimmed = name?.trimmingCharacters(in: .whitespaces) ?? ""
        let accName = accountName?.trimmingCharacters(in: .whitespaces)
        var display = trimmed
        switch inv.kind {
        case .device, .recovery:
            guard let p = linkTarget(inv) else { throw fail(404, "not_found", "invalid or expired token") }
            display = p.name
        default:
            if trimmed.isEmpty { throw fail(400, "invalid", "name is required") }
            if inv.kind != .member && (accName ?? "").isEmpty { throw fail(400, "invalid", "account_name is required") }
        }
        db.pending = (token, display, accName)
        return Self.creationOptions(rpID: origin.host, name: display)
    }

    public func registerFinish(credential: Data) async throws -> SignedIn {
        try await gate()
        guard let p = db.pending, let i = db.invites.firstIndex(where: { $0.token == p.token && !$0.used }) else {
            throw fail(404, "not_found", "invalid or expired token")
        }
        let inv = db.invites[i]
        db.invites[i].used = true
        db.pending = nil
        let t = now()
        let person: MPerson
        switch inv.kind {
        case .device:
            guard let target = linkTarget(inv) else { throw fail(404, "not_found", "invalid or expired token") }
            person = target
            db.passkeys.append(MPasskey(id: newID("pk"), person: person.id, name: "Family Hub AI", createdAt: t,
                                        lastUsedAt: t, app: "Family Hub AI"))
            audit("auth.device", account: person.account, target: person.id)
        case .recovery:
            guard let target = linkTarget(inv), let by = inv.createdBy,
                  let issuer = db.people.first(where: { $0.id == by })
            else { throw fail(404, "not_found", "invalid or expired token") }
            person = target
            db.passkeys.removeAll { $0.person == person.id }
            db.sessions.removeAll { $0.person == person.id }
            for j in db.invites.indices where !db.invites[j].used
                && (db.invites[j].personID == person.id || db.invites[j].createdBy == person.id) {
                db.invites[j].used = true
            }
            db.passkeys.append(MPasskey(id: newID("pk"), person: person.id, name: "Family Hub AI", createdAt: t,
                                        lastUsedAt: t, app: "Family Hub AI"))
            if let k = db.people.firstIndex(where: { $0.id == person.id }) {
                db.people[k].notice = RecoveryNotice(at: t, by: PersonRef(id: issuer.id, name: issuer.name))
            }
            audit("auth.recover", account: person.account, target: person.id, detail: ["by": issuer.id])
        default:
            var accountID = inv.account ?? ""
            if inv.kind == .setup {
                accountID = newID("acc")
                db.accounts.append(MAccount(id: accountID, name: p.accountName ?? "", createdAt: t))
            } else if inv.kind == .owner, let name = p.accountName, !name.isEmpty,
                      let a = db.accounts.firstIndex(where: { $0.id == accountID }) {
                db.accounts[a].name = name
            }
            person = MPerson(id: newID("per"), account: accountID, name: p.name,
                             role: inv.kind == .member ? .member : .owner, superadmin: inv.kind == .setup, joinedAt: t)
            db.people.append(person)
            db.passkeys.append(MPasskey(id: newID("pk"), person: person.id, name: "Family Hub AI", createdAt: t,
                                        lastUsedAt: t, app: "Family Hub AI"))
            audit(inv.kind == .member ? "auth.join" : "auth.register", account: accountID)
        }
        let session = openSession(for: person)
        let fresh = db.people.first { $0.id == person.id } ?? person
        let m = me(fresh)
        return SignedIn(person: m.person, account: m.account, session: session)
    }

    public func loginBegin() async throws -> WebAuthnOptions {
        try await gate()
        return Self.requestOptions(rpID: origin.host)
    }

    public func loginFinish(credential: Data) async throws -> SignedIn {
        try await gate()
        let withKey = { (id: String) in self.db.passkeys.contains { $0.person == id } }
        let person = db.people.first { $0.id == db.lastPerson && withKey($0.id) } ?? db.people.first { withKey($0.id) }
        guard let person else { throw fail(400, "invalid", "unknown passkey") }
        if conditions.accessEnded { throw fail(403, "access_ended", "your access has ended") }
        let session = openSession(for: person)
        audit("auth.login", account: person.account)
        let m = me(person)
        return SignedIn(person: m.person, account: m.account, session: session)
    }

    public func stepUpBegin() async throws -> WebAuthnOptions {
        try await gate()
        try viewer()
        return Self.requestOptions(rpID: origin.host)
    }

    public func stepUpFinish(credential: Data) async throws -> StepUp {
        try await gate()
        let v = try viewer()
        db.stepUpUntil = now().addingTimeInterval(Self.stepUpWindow)
        audit("auth.stepup", account: v.account)
        return StepUp(stepUpUntil: db.stepUpUntil)
    }

    public func logout() async throws {
        if let id = db.sessionID { db.sessions.removeAll { $0.id == id } }
        forgetSession()
        db.stepUpUntil = .distantPast
        try await gate()
    }

    static func creationOptions(rpID: String, name: String) -> WebAuthnOptions {
        let challenge = Data((0..<32).map { _ in UInt8.random(in: 0...255) }).base64URL
        let user = Data((0..<16).map { _ in UInt8.random(in: 0...255) }).base64URL
        let obj: [String: Any] = [
            "rp": ["name": "Family Hub", "id": rpID],
            "user": ["id": user, "name": name.isEmpty ? "person" : name, "displayName": name.isEmpty ? "person" : name],
            "challenge": challenge,
            "pubKeyCredParams": [["type": "public-key", "alg": -7], ["type": "public-key", "alg": -257]],
            "timeout": 300_000,
            "authenticatorSelection": ["residentKey": "required", "requireResidentKey": true,
                                       "userVerification": "required"],
            "attestation": "none",
        ]
        return WebAuthnOptions(json: (try? JSONSerialization.data(withJSONObject: obj, options: [.sortedKeys])) ?? Data())
    }

    static func requestOptions(rpID: String) -> WebAuthnOptions {
        let challenge = Data((0..<32).map { _ in UInt8.random(in: 0...255) }).base64URL
        let obj: [String: Any] = ["challenge": challenge, "rpId": rpID, "timeout": 300_000,
                                  "userVerification": "required", "allowCredentials": [] as [Any]]
        return WebAuthnOptions(json: (try? JSONSerialization.data(withJSONObject: obj, options: [.sortedKeys])) ?? Data())
    }

    // MARK: Me

    public func me() async throws -> Me {
        try await gate()
        return me(try viewer())
    }

    public func acknowledgeRecoveryNotice() async throws {
        try await gate()
        let v = try viewer()
        if let i = db.people.firstIndex(where: { $0.id == v.id }) { db.people[i].notice = nil }
    }

    public func passkeys() async throws -> [Passkey] {
        try await gate()
        let v = try viewer()
        return db.passkeys.filter { $0.person == v.id }
            .map { Passkey(id: $0.id, name: $0.name, createdAt: $0.createdAt, lastUsedAt: $0.lastUsedAt, app: $0.app) }
    }

    public func passkeyBegin() async throws -> WebAuthnOptions {
        try await gate()
        let v = try viewer(stepUp: true)
        return Self.creationOptions(rpID: origin.host, name: v.name)
    }

    public func passkeyFinish(credential: Data, name: String?) async throws -> Passkey {
        try await gate()
        let v = try viewer()
        let n = db.passkeys.filter { $0.person == v.id }.count + 1
        let pk = MPasskey(id: newID("pk"), person: v.id, name: name?.isEmpty == false ? name! : "Passkey \(n)",
                          createdAt: now())
        db.passkeys.append(pk)
        audit("auth.passkey.add", account: v.account)
        return Passkey(id: pk.id, name: pk.name, createdAt: pk.createdAt)
    }

    public func renamePasskey(id: String, name: String) async throws -> Passkey {
        try await gate()
        let v = try viewer()
        guard let i = db.passkeys.firstIndex(where: { $0.id == id && $0.person == v.id }) else {
            throw fail(404, "not_found", "no such passkey")
        }
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { throw fail(400, "invalid", "name is required") }
        db.passkeys[i].name = trimmed
        let k = db.passkeys[i]
        return Passkey(id: k.id, name: k.name, createdAt: k.createdAt, lastUsedAt: k.lastUsedAt, app: k.app)
    }

    public func deletePasskey(id: String) async throws {
        try await gate()
        let v = try viewer(stepUp: true)
        let mine = db.passkeys.filter { $0.person == v.id }
        guard mine.contains(where: { $0.id == id }) else { throw fail(404, "not_found", "no such passkey") }
        guard mine.count > 1 else { throw fail(409, "conflict", "the last passkey cannot be deleted") }
        db.passkeys.removeAll { $0.id == id }
        rotate(v)
        audit("auth.passkey.delete", account: v.account)
    }

    public func revokeOtherSessions() async throws {
        try await gate()
        let v = try viewer(stepUp: true)
        rotate(v)
        audit("auth.sessions.revoke", account: v.account)
    }

    public func sessions() async throws -> [SessionInfo] {
        try await gate()
        let v = try viewer()
        let t = now()
        let mine = db.sessions.filter { $0.person == v.id && $0.expiresAt > t && t.timeIntervalSince($0.lastSeenAt) < 12 * 3600 }
        return mine.map { s in
            let label: String
            switch (s.client, s.platform) {
            case let (c?, p?): label = "\(c) on \(p)"
            case let (c?, nil): label = c
            case let (nil, p?): label = "\(s.kind == .app ? "App" : "Browser") on \(p)"
            case (nil, nil): label = s.kind == .app ? "App" : "Browser"
            }
            return SessionInfo(id: s.id, kind: s.kind, label: label, client: s.client, platform: s.platform,
                               createdAt: s.createdAt, lastSeenAt: s.lastSeenAt, expiresAt: s.expiresAt,
                               current: s.id == db.sessionID)
        }.sorted { a, b in a.current != b.current ? a.current : a.lastSeenAt > b.lastSeenAt }
    }

    public func deleteSession(id: String) async throws {
        try await gate()
        let v = try viewer()
        if id == db.sessionID {
            audit("auth.logout", account: v.account)
            db.sessions.removeAll { $0.id == id }
            forgetSession()
            return
        }
        guard db.sessions.contains(where: { $0.id == id && $0.person == v.id }) else {
            throw fail(404, "not_found", "no such session")
        }
        try viewer(stepUp: true)
        db.sessions.removeAll { $0.id == id }
        audit("auth.session.revoke", account: v.account, detail: ["session": id])
    }

    private func liveDeviceLinks(_ v: MPerson) -> [MInvite] {
        db.invites.filter { $0.kind == .device && $0.personID == v.id && !$0.used && $0.expiresAt > now() }
    }

    public func deviceLinks() async throws -> [DeviceLink] {
        try await gate()
        let v = try viewer()
        return liveDeviceLinks(v).map { DeviceLink(id: $0.id, createdAt: $0.createdAt, expiresAt: $0.expiresAt) }
    }

    public func createDeviceLink() async throws -> CreatedLink {
        try await gate()
        let v = try viewer(stepUp: true)
        guard liveDeviceLinks(v).count < 5 else { throw fail(409, "conflict", "withdraw a pending device link first") }
        let t = now()
        let inv = MInvite(id: newID("inv"), token: Self.newToken(), kind: .device, account: v.account, name: v.name,
                          createdAt: t, expiresAt: t.addingTimeInterval(86400), personID: v.id, createdBy: v.id)
        db.invites.append(inv)
        audit("auth.device-link.create", account: v.account, target: inv.id)
        return CreatedLink(id: inv.id, url: "\(origin.string)/join#t=\(inv.token)", expiresAt: inv.expiresAt)
    }

    public func deleteDeviceLink(id: String) async throws {
        try await gate()
        let v = try viewer()
        guard let i = db.invites.firstIndex(where: { $0.id == id && $0.kind == .device && $0.personID == v.id
                && !$0.used && $0.expiresAt > now() })
        else { throw fail(404, "not_found", "no such link") }
        db.invites.remove(at: i)
        audit("auth.device-link.revoke", account: v.account, target: id)
    }

    // MARK: Account

    func visible(to account: String) -> [MModule] {
        db.modules.filter { $0.visibility.all || $0.visibility.accounts.contains(account) }
    }

    func switchIndex(_ account: String, _ module: String) -> Int {
        if let i = db.switches.firstIndex(where: { $0.account == account && $0.module == module }) { return i }
        db.switches.append(MSwitch(account: account, module: module, enabled: false, set: [:], healthy: true))
        return db.switches.count - 1
    }

    private func personalIndex(_ v: MPerson, _ module: String) -> Int {
        if let i = db.personal.firstIndex(where: { $0.account == v.account && $0.person == v.id && $0.module == module }) {
            return i
        }
        db.personal.append(MPersonal(account: v.account, person: v.id, module: module, set: [:], configured: false))
        return db.personal.count - 1
    }

    func connected(_ v: MPerson, _ module: String) -> Bool {
        db.personal.contains { $0.account == v.account && $0.person == v.id && $0.module == module && $0.configured }
    }

    private func writable(_ v: MPerson, _ module: String) -> MModule? {
        guard let m = db.modules.first(where: { $0.id == module }) else { return nil }
        if visible(to: v.account).contains(where: { $0.id == m.id }) { return m }
        return m.manifest.setupScope == .person && connected(v, m.id) ? m : nil
    }

    private func leaving(_ v: MPerson) -> [LeavingModule] {
        db.modules.filter { $0.manifest.setupScope == .person && connected(v, $0.id) }.compactMap { m in
            let isVisible = visible(to: v.account).contains { $0.id == m.id }
            if isVisible && db.switches[switchIndex(v.account, m.id)].enabled { return nil }
            return LeavingModule(id: m.id, name: m.manifest.name, hidden: !isVisible)
        }
    }

    func configured(_ account: String, _ module: String) -> Bool {
        let m = db.modules.first { $0.id == module }
        let s = db.switches[switchIndex(account, module)]
        return (m?.manifest.setup ?? []).filter(\.required).allSatisfy { s.set[$0.key] == true } && s.error == nil
    }

    private func accountModule(_ account: String, _ module: String) -> AccountModule {
        let m = db.modules.first { $0.id == module }
        let s = db.switches[switchIndex(account, module)]
        let man = m?.manifest
        return AccountModule(id: module, name: man?.name ?? module, description: man?.description ?? "",
                             enabled: s.enabled, configured: configured(account, module),
                             healthy: s.healthy && m?.state == .running, mcpURL: "\(origin.string)/mcp/\(module)",
                             setupScope: man?.setupScope ?? .account, setupSteps: man?.setupSteps ?? [],
                             setupErrors: man?.setupErrors ?? [:],
                             // A tab is for the people who see the module among the family's services: on only.
                             tab: s.enabled ? elementsTab(module) ?? catalog.tabs[module] : nil,
                             hasSetup: man.map { !$0.setup.isEmpty })
    }

    private func liveRecovery(for person: MPerson) -> RecoveryLinkInfo? {
        guard let inv = db.invites.last(where: { $0.kind == .recovery && $0.personID == person.id && !$0.used
                && $0.expiresAt > now() }),
              linkTarget(inv) != nil, let by = inv.createdBy, let issuer = db.people.first(where: { $0.id == by })
        else { return nil }
        return RecoveryLinkInfo(id: inv.id, createdAt: inv.createdAt, expiresAt: inv.expiresAt,
                                createdBy: PersonRef(id: issuer.id, name: issuer.name))
    }

    /// What the hub says about the viewer recovering a person: the key only when they may (the link, or `null`).
    private func recoveryState(of person: MPerson, for viewer: MPerson) -> RecoveryState {
        Self.mayRecover(viewer, person) ? .allowed(liveRecovery(for: person)) : .notAllowed
    }

    public func account() async throws -> Account {
        try await gate()
        let v = try viewer()
        let a = db.accounts.first { $0.id == v.account }
        let members = db.people.filter { $0.account == v.account }.map { p in
            Member(id: p.id, name: p.name, role: p.role, joinedAt: p.joinedAt, you: p.id == v.id,
                   recovery: recoveryState(of: p, for: v))
        }
        // Invites are the owners' business: a member sees the account but not its pending invites.
        let invites = v.role != .owner ? [] : db.invites.filter { $0.account == v.account && $0.kind == .member
            && !$0.used && $0.expiresAt > now() }
            .map { InviteRow(id: $0.id, name: $0.name, expiresAt: $0.expiresAt) }
        let modules = visible(to: v.account)
            .filter { m in
                let s = db.switches[switchIndex(v.account, m.id)]
                return v.role == .owner || (s.enabled && Self.allows(s.access, v))
            }
            .map { accountModule(v.account, $0.id) }
            // The owner reads who may use each module; a member never does.
            .map { m in
                var m = m
                if v.role == .owner { m.access = db.switches[switchIndex(v.account, m.id)].access }
                return m
            }
            .map { m in
                guard conditions.tabPins != .unsupported, var tab = m.tab else { return m }
                var m = m
                tab.pinned = isPinned(v, m.id)
                m.tab = tab
                return m
            }
        // The family's colours, as the hub gives them: by joining, the creator first, ties broken by id.
        let order = db.people.filter { $0.account == v.account }.sorted { ($0.joinedAt, $0.id) < ($1.joinedAt, $1.id) }
        let colors = Dictionary(uniqueKeysWithValues: order.enumerated().map { i, p in
            (p.id, PeoplePalette.familyOrder[i % PeoplePalette.familyOrder.count])
        })
        return Account(id: v.account, name: a?.name ?? "", members: members, invites: invites, modules: modules,
                       leaving: leaving(v), selfDelete: conditions.selfDelete ? selfDeleteState(v) : nil,
                       peopleColors: colors)
    }

    /// What the hub says about the viewer deleting themselves (gatekeeper `people.Service.Leave`): the superadmin
    /// never; an owner while another owner of the account remains; a member always. The demo shows the whole flow,
    /// whatever the rules.
    private func selfDeleteState(_ v: MPerson) -> SelfDelete {
        if db.scenario == .demo { return .allowed }
        if v.superadmin { return .superadmin }
        if v.role == .owner, !db.people.contains(where: { $0.account == v.account && $0.id != v.id && $0.role == .owner }) {
            return .lastOwner
        }
        return .allowed
    }

    public func deleteMe(confirm: String) async throws {
        try await gate()
        guard conditions.selfDelete else { throw fail(404, "not_found", "not found") }
        // The order of the hub: the session, the refusals, the step-up, the body.
        var v = try viewer()
        if let refusal = conditions.selfDeleteRefusal {
            throw fail(409, refusal.rawValue, "refused")
        }
        switch selfDeleteState(v) {
        case .allowed: break
        case .lastOwner: throw fail(409, "last_owner", "you are the last owner of the account: delete the account instead")
        case .superadmin: throw fail(409, "superadmin", "the superadmin cannot delete their own account here")
        }
        v = try viewer(stepUp: true)
        guard confirm == v.name else { throw fail(400, "invalid", "confirm must equal your name") }
        audit("account.member.leave", account: v.account, target: v.name, detail: ["role": v.role.rawValue])
        db.people.removeAll { $0.id == v.id }
        db.grants.removeAll { $0.person == v.id }
        db.passkeys.removeAll { $0.person == v.id }
        db.sessions.removeAll { $0.person == v.id }
        db.personal.removeAll { $0.person == v.id }
        forgetSession()
    }

    public func deleteAccount(confirm: String) async throws {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        guard let a = db.accounts.first(where: { $0.id == v.account }), confirm == a.name else {
            throw fail(400, "invalid", "confirm must equal the account name")
        }
        if let module = db.failDeleteOnce {
            db.failDeleteOnce = nil
            throw fail(502, "upstream", "a module did not erase the account", module: module)
        }
        if let kept = db.switches.first(where: { s in s.account == a.id && !db.modules.contains { $0.id == s.module } }) {
            throw fail(502, "upstream", "a module is not installed and may hold the family data", module: kept.module,
                       reason: "not_deployed")
        }
        let people = Set(db.people.filter { $0.account == a.id }.map(\.id))
        db.accounts.removeAll { $0.id == a.id }
        db.people.removeAll { $0.account == a.id }
        db.passkeys.removeAll { people.contains($0.person) }
        db.sessions.removeAll { people.contains($0.person) }
        db.grants.removeAll { $0.account == a.id }
        db.switches.removeAll { $0.account == a.id }
        db.personal.removeAll { $0.account == a.id }
        db.invites.removeAll { $0.account == a.id }
        db.audit.removeAll { $0.account == a.id }
        forgetSession()
        audit("account.delete", target: a.id)
    }

    public func createInvite(_ request: InviteRequest) async throws -> CreatedLink {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        let name = request.name.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { throw fail(400, "invalid", "name is required") }
        let t = now()
        let inv = MInvite(id: newID("inv"), token: Self.newToken(), kind: .member, account: v.account, name: name,
                          createdAt: t, expiresAt: t.addingTimeInterval(86400), createdBy: v.id)
        db.invites.append(inv)
        audit("account.invite.create", account: v.account, target: name)
        return CreatedLink(id: inv.id, url: "\(origin.string)/join#t=\(inv.token)", expiresAt: inv.expiresAt)
    }

    public func deleteInvite(id: String) async throws {
        try await gate()
        let v = try viewer(owner: true)
        guard let i = db.invites.firstIndex(where: { $0.id == id && $0.account == v.account
                && ($0.kind == .member || $0.kind == .owner) })
        else { throw fail(404, "not_found", "no such invite") }
        let inv = db.invites.remove(at: i)
        audit("account.invite.revoke", account: v.account, target: inv.name)
    }

    public func removeMember(id: String) async throws {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        guard id != v.id else { throw fail(400, "invalid", "you cannot remove yourself") }
        guard let p = db.people.first(where: { $0.id == id && $0.account == v.account }) else {
            throw fail(404, "not_found", "no such member")
        }
        db.people.removeAll { $0.id == p.id }
        db.grants.removeAll { $0.person == p.id }
        db.passkeys.removeAll { $0.person == p.id }
        db.sessions.removeAll { $0.person == p.id }
        db.personal.removeAll { $0.person == p.id }
        audit("account.member.remove", account: v.account, target: p.name)
    }

    private func issueRecovery(_ v: MPerson, _ target: MPerson) throws -> CreatedRecoveryLink {
        guard Self.mayRecover(v, target) else { throw fail(403, "recovery_refused", "you may not recover this person") }
        for i in db.invites.indices where db.invites[i].kind == .recovery && db.invites[i].personID == target.id {
            db.invites[i].used = true
        }
        let t = now()
        let inv = MInvite(id: newID("inv"), token: Self.newToken(), kind: .recovery, account: target.account,
                          name: target.name, createdAt: t, expiresAt: t.addingTimeInterval(86400),
                          personID: target.id, createdBy: v.id)
        db.invites.append(inv)
        audit("account.recovery.create", account: target.account, target: target.id, detail: ["invite": inv.id])
        return CreatedRecoveryLink(id: inv.id, url: "\(origin.string)/join#t=\(inv.token)", expiresAt: inv.expiresAt,
                                   person: PersonRef(id: target.id, name: target.name))
    }

    private func withdrawRecovery(_ v: MPerson, _ target: MPerson) throws {
        guard let i = db.invites.lastIndex(where: { $0.kind == .recovery && $0.personID == target.id && !$0.used
                && $0.expiresAt > now() }),
              db.invites[i].createdBy == v.id || Self.mayRecover(v, target)
        else { throw fail(404, "not_found", "no live recovery link") }
        db.invites[i].used = true
        audit("account.recovery.revoke", account: target.account, target: target.id,
              detail: ["invite": db.invites[i].id])
    }

    public func createMemberRecovery(personID: String) async throws -> CreatedRecoveryLink {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        guard let target = db.people.first(where: { $0.id == personID && $0.account == v.account }) else {
            throw fail(404, "not_found", "no such member")
        }
        return try issueRecovery(v, target)
    }

    public func deleteMemberRecovery(personID: String) async throws {
        try await gate()
        let v = try viewer(owner: true)
        guard let target = db.people.first(where: { $0.id == personID && $0.account == v.account }) else {
            throw fail(404, "not_found", "no such member")
        }
        try withdrawRecovery(v, target)
    }

    public func connections() async throws -> [Connection] {
        try await gate()
        let v = try viewer()
        let name = { (id: String) in self.db.people.first { $0.id == id }?.name ?? "" }
        return db.grants.filter { $0.account == v.account && (v.role == .owner || $0.person == v.id) }.map {
            Connection(id: $0.grantID, resource: ResourceRef(id: $0.module), assistant: $0.assistant,
                       clientName: $0.clientName, person: PersonRef(id: $0.person, name: name($0.person)),
                       createdAt: $0.createdAt, lastUsedAt: $0.lastUsedAt)
        }
    }

    public func revokeConnection(id: String) async throws {
        try await gate()
        let v = try viewer(stepUp: conditions.revokeNeedsStepUp)
        guard let g = db.grants.first(where: { $0.grantID == id && $0.account == v.account }) else {
            throw fail(404, "not_found", "no such connection")
        }
        guard g.person == v.id || v.role == .owner else { throw fail(403, "forbidden", "not yours") }
        db.grants.removeAll { $0.grantID == id }
        audit("oauth.grant.revoke", account: v.account, target: g.module)
    }

    private func auditOut(_ list: [MAudit], before: String?, limit: Int) -> [AuditEntry] {
        let sorted = list.sorted { $0.id > $1.id }
        let from = before.flatMap { b in sorted.firstIndex { $0.id < b } } ?? (before == nil ? 0 : sorted.count)
        let n = limit > 0 ? limit : 50
        return sorted[from...].prefix(n).map { e in
            AuditEntry(id: e.id, at: e.at, action: e.action, actorID: e.actor,
                       actorName: e.actor.flatMap { a in db.people.first { $0.id == a }?.name }, target: e.target,
                       detail: e.detail ?? [:], ip: e.ip)
        }
    }

    public func accountAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        try await gate()
        let v = try viewer()
        let family = db.audit.filter { $0.account == v.account }
        if v.role == .owner { return auditOut(family, before: before, limit: limit) }
        // A member sees what they did or what was done to them, and no one else's address.
        let own = family.filter { $0.actor == v.id || $0.target == v.id }.map { e -> MAudit in
            var x = e
            if e.actor != v.id { x.ip = nil }
            return x
        }
        return auditOut(own, before: before, limit: limit)
    }

    // MARK: The family's modules

    public func setModuleEnabled(id: String, enabled: Bool) async throws {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        guard visible(to: v.account).contains(where: { $0.id == id }) else {
            throw fail(404, "not_found", "no such module")
        }
        db.switches[switchIndex(v.account, id)].enabled = enabled
        audit(enabled ? "module.enable" : "module.disable", account: v.account, target: id)
    }

    private func setupState(_ v: MPerson, _ module: String) -> SetupState {
        let man = db.modules.first { $0.id == module }?.manifest
        let personal = man?.setupScope == .person
        let set: [String: Bool]
        let error: String?
        let configured: Bool
        var current: String?
        if personal {
            let p = db.personal[personalIndex(v, module)]
            (set, error, configured, current) = (p.set, p.error, p.configured, p.step)
        } else {
            let s = db.switches[switchIndex(v.account, module)]
            (set, error, configured) = (s.set, s.error, self.configured(v.account, module))
        }
        let fields = man?.setup ?? []
        let steps = man?.setupSteps ?? []
        let step = steps.first { $0.id == current } ?? steps.first
        let sealedHere = fields.contains { $0.type == .sealed && (step == nil || $0.step == step?.id) }
        // The module's codes of this step's code fields only, as the hub passes them on: only to the person doing the
        // setup (the owner of a family's), and none while the module is hidden or off for the viewer.
        let shown = Set(fields.filter { $0.type == .code && $0.step == step?.id }.map(\.key))
        let sw = db.switches[switchIndex(v.account, module)]
        let on = visible(to: v.account).contains { $0.id == module } && sw.enabled && Self.allows(sw.access, v)
        let doesSetup = personal || v.role == .owner
        let codes = on && doesSetup ? (db.setupCodes[module] ?? [:]).filter { shown.contains($0.key) } : [:]
        return SetupState(
            fields: fields.map { SetupField(key: $0.key, label: $0.label, type: $0.type, required: $0.required,
                                            set: set[$0.key] == true, step: $0.step) },
            configured: configured, error: error, step: step?.id, key: sealedHere ? FakeData.sealKey : nil,
            note: step?.note, errorText: error.flatMap { man?.setupErrors[$0] }, codes: codes)
    }

    /// The hub's rule: the owner always, everyone while the module is open to the family, else the people listed.
    static func allows(_ access: ModuleAccess, _ person: MPerson) -> Bool {
        person.role == .owner || access.mode == .all || access.people.contains(person.id)
    }

    public func setModuleAccess(id: String, access: ModuleAccess) async throws -> ModuleAccess {
        try await gate()
        let v = try viewer(owner: true, stepUp: true)
        // Allowed while the module is off, so the owner can prepare the list.
        guard visible(to: v.account).contains(where: { $0.id == id }) else {
            throw fail(404, "not_found", "no such module")
        }
        let family = db.people.filter { $0.account == v.account }
        var stored = ModuleAccess.all
        if access.mode == .selected {
            let owners = Set(family.filter { $0.role == .owner }.map(\.id))
            let known = Set(family.map(\.id))
            guard access.people.count <= 100, access.people.allSatisfy(known.contains) else {
                throw fail(400, "invalid", "people must be people of the family")
            }
            stored = .selected(Array(Set(access.people).subtracting(owners)).sorted())
        }
        let i = switchIndex(v.account, id)
        db.switches[i].access = stored
        // A person left out loses their connections to the module; their data stays.
        let before = db.grants.count
        db.grants.removeAll { g in
            g.account == v.account && g.module == id
                && family.first(where: { $0.id == g.person }).map { !Self.allows(stored, $0) } == true
        }
        db.accessChanges.append("\(id):\(stored.mode.rawValue):\(stored.people.joined(separator: ","))")
        audit("module.access", account: v.account, target: id,
              detail: ["mode": stored.mode.rawValue, "people": String(stored.people.count),
                       "revoked": String(before - db.grants.count)])
        return stored
    }

    /// Every access change that reached the hub so far, oldest first: `module:mode:person,person`.
    public func receivedAccessChanges() -> [String] { db.accessChanges }

    public func setup(moduleID: String) async throws -> SetupState {
        try await gate("setup:\(moduleID)")
        let v = try viewer()
        guard writable(v, moduleID) != nil else { throw fail(404, "not_found", "no such module") }
        try readCodeStep(v, moduleID)
        return setupState(v, moduleID)
    }

    /// Every key of the manifest but the code fields' set to "": the disconnect.
    static func signOut(_ setup: [ManifestSetupField], _ values: [String: String]) -> Bool {
        let keys = setup.filter { $0.type != .code }
        return !keys.isEmpty && values.count == keys.count && keys.allSatisfy { values[$0.key] == "" }
    }

    /// The sealed form (`sealed.v1.<kid>.<base64url of 384 bytes>`), or "".
    static func sealedForm(_ value: String) -> (kid: String, ok: Bool)? {
        if value.isEmpty { return ("", true) }
        let parts = value.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4, parts[0] == "sealed", parts[1] == "v1", !parts[2].isEmpty, parts[2].count <= 64,
              value.count <= 4096, let raw = Data(base64URL: String(parts[3])), raw.count == 384
        else { return nil }
        return (String(parts[2]), true)
    }

    public func putSetup(moduleID: String, values: [String: String]) async throws -> SetupState {
        try await gate()
        let v = try viewer()
        let m = writable(v, moduleID)
        let personal = m?.manifest.setupScope == .person
        if let m, personal {
            let on = visible(to: v.account).contains { $0.id == m.id } && db.switches[switchIndex(v.account, m.id)].enabled
            if !on && !Self.signOut(m.manifest.setup, values) {
                throw fail(403, "module_off", "the module is switched off for the account")
            }
        }
        try viewer(owner: !personal, stepUp: true)
        guard let m else { throw fail(404, "not_found", "no such module") }
        for (k, val) in values {
            guard let f = m.manifest.setup.first(where: { $0.key == k }) else {
                throw fail(400, "invalid", "\(k) is not a setup field of this module")
            }
            if f.type == .sealed && Self.sealedForm(val) == nil {
                throw fail(400, "invalid", "the value of \(k) must be sealed in the browser")
            }
            // A code is the module's to show: a PUT never carries its key.
            if f.type == .code { throw fail(400, "invalid", "\(k) is a code the module shows") }
        }
        db.setupPuts.append("\(m.id):" + values.keys.sorted().joined(separator: ","))
        if m.id == FakeData.linkedID {
            linkedPut(personalIndex(v, m.id), setup: m.manifest.setup, values: values)
        } else if personal {
            personalPut(personalIndex(v, m.id), setup: m.manifest.setup, values: values)
        } else {
            let i = switchIndex(v.account, m.id)
            for (k, val) in values { db.switches[i].set[k] = !val.isEmpty }
            // The mock portal refuses the password "wrong", like a real one refusing bad credentials.
            db.switches[i].error = values["password"] == "wrong" ? "invalid_credentials" : nil
            if db.switches[i].error != nil { db.switches[i].set["password"] = false } else { db.switches[i].healthy = true }
        }
        audit("module.setup", account: v.account, target: m.id)
        return setupState(v, m.id)
    }

    /// The notebook's two-step sign-in (web/src/mocks/personal.ts), without opening the sealed password.
    private func personalPut(_ i: Int, setup: [ManifestSetupField], values: [String: String]) {
        if values.isEmpty { return }
        if Self.signOut(setup, values) {
            db.personal[i].set = [:]
            db.personal[i].step = nil
            db.personal[i].error = nil
            db.personal[i].configured = false
            return
        }
        db.personal[i].error = nil
        if (db.personal[i].step ?? "login") == "login" {
            if let login = values["login"], !login.isEmpty {
                db.personal[i].set = ["login": true]
                db.personal[i].step = "code"
                db.personal[i].configured = false
            }
            return
        }
        if values["code"] == "000000" {
            db.personal[i].set["code"] = false
            db.personal[i].error = "invalid_code"
            return
        }
        if let code = values["code"], !code.isEmpty { db.personal[i].set["code"] = true }
        if db.personal[i].set["code"] != true {
            db.personal[i].error = "invalid_code"
            return
        }
        guard let password = values["password"], !password.isEmpty, let sealed = Self.sealedForm(password) else {
            db.personal[i].error = "password_required"
            return
        }
        if sealed.kid != FakeData.sealKey.kid {
            db.personal[i].error = "key_expired"
            return
        }
        db.personal[i].set = ["login": true]
        db.personal[i].step = nil
        db.personal[i].configured = true
    }

    public func moduleStatus(id: String) async throws -> ModuleStatus {
        try await gate("moduleStatus:\(id)")
        let v = try viewer()
        let am = accountModule(v.account, id)
        if am.setupScope == .person {
            return ModuleStatus(configured: db.personal[personalIndex(v, am.id)].configured, healthy: am.healthy)
        }
        let s = db.switches[switchIndex(v.account, id)]
        let detail = s.error == "invalid_credentials" ? "The portal refused the saved login."
            : !am.healthy ? "The portal does not answer (HTTP 503)." : nil
        return ModuleStatus(configured: am.configured, healthy: am.healthy, detail: detail)
    }

    public func moduleIcons() async throws -> [String: String] {
        try await gate()
        let v = try viewer()
        let mods = v.superadmin ? db.modules : visible(to: v.account)
        var out: [String: String] = [:]
        let icons = allIcons
        for m in mods { if let icon = icons[m.id] { out[m.id] = icon.hash } }
        return out
    }

    public func moduleIcon(id: String, hash: String) async throws -> Data {
        try await gate("moduleIcon:\(id)")
        let v = try viewer()
        let mods = v.superadmin ? db.modules : visible(to: v.account)
        guard mods.contains(where: { $0.id == id }), let icon = allIcons[id], let data = Data(base64Encoded: icon.png)
        else { throw fail(404, "not_found", "no such icon") }
        return data
    }

    // MARK: Superadmin: families

    public func adminAccounts() async throws -> [AdminAccount] {
        try await gate()
        let viewer = try viewer(superadmin: true)
        return db.accounts.map { a in
            let owners = db.people.filter { $0.account == a.id && $0.role == .owner && !$0.superadmin }
                .sorted { $0.joinedAt < $1.joinedAt }
                .map { AdminOwner(id: $0.id, name: $0.name, recovery: recoveryState(of: $0, for: viewer)) }
            return AdminAccount(
                id: a.id, name: a.name, members: db.people.filter { $0.account == a.id }.count,
                modules: db.switches.filter { s in s.account == a.id && s.enabled && db.modules.contains { $0.id == s.module } }.count,
                createdAt: a.createdAt, owners: owners)
        }
    }

    public func createAdminAccount(name: String, ownerName: String) async throws -> AdminAccountCreated {
        try await gate()
        let v = try viewer(superadmin: true, stepUp: true)
        let n = name.trimmingCharacters(in: .whitespaces), o = ownerName.trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty, !o.isEmpty else { throw fail(400, "invalid", "name and owner_name are required") }
        let t = now()
        let a = MAccount(id: newID("acc"), name: n, createdAt: t)
        db.accounts.append(a)
        let inv = MInvite(id: newID("inv"), token: Self.newToken(), kind: .owner, account: a.id, name: o, createdAt: t,
                          expiresAt: t.addingTimeInterval(86400), createdBy: v.id)
        db.invites.append(inv)
        audit("account.create", target: a.id)
        return AdminAccountCreated(account: AccountRef(id: a.id, name: a.name),
                                   invite: .init(url: "\(origin.string)/join#t=\(inv.token)", expiresAt: inv.expiresAt))
    }

    public func deleteAdminAccount(id: String, confirm: String) async throws {
        try await gate()
        let v = try viewer(superadmin: true, stepUp: true)
        guard id != v.account else { throw fail(409, "conflict", "delete your own account from the account page") }
        guard let a = db.accounts.first(where: { $0.id == id }) else { throw fail(404, "not_found", "no such account") }
        guard confirm == a.name else { throw fail(400, "invalid", "confirm must equal the account name") }
        let people = Set(db.people.filter { $0.account == a.id }.map(\.id))
        db.accounts.removeAll { $0.id == a.id }
        db.people.removeAll { $0.account == a.id }
        db.passkeys.removeAll { people.contains($0.person) }
        db.sessions.removeAll { people.contains($0.person) }
        db.switches.removeAll { $0.account == a.id }
        db.personal.removeAll { $0.account == a.id }
        db.grants.removeAll { $0.account == a.id }
        audit("account.delete", target: a.id)
    }

    public func createOwnerRecovery(personID: String) async throws -> CreatedRecoveryLink {
        try await gate()
        let v = try viewer(superadmin: true, stepUp: true)
        guard let target = db.people.first(where: { $0.id == personID && $0.role == .owner }) else {
            throw fail(404, "not_found", "no such owner")
        }
        return try issueRecovery(v, target)
    }

    public func deleteOwnerRecovery(personID: String) async throws {
        try await gate()
        let v = try viewer(superadmin: true)
        guard let target = db.people.first(where: { $0.id == personID && $0.role == .owner }) else {
            throw fail(404, "not_found", "no such owner")
        }
        try withdrawRecovery(v, target)
    }

    public func adminAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        try await gate()
        try viewer(superadmin: true)
        return auditOut(db.audit.filter { $0.account == nil }, before: before, limit: limit)
    }

    // MARK: Superadmin: modules

    private func adminModule(_ m: MModule) -> AdminModule {
        AdminModule(id: m.id, name: m.manifest.name, version: m.manifest.version, repo: m.repo, path: m.path,
                    commit: m.commit, tag: m.tag, state: m.state, deployedAt: m.deployedAt, visibility: m.visibility,
                    enabledIn: db.switches.filter { $0.module == m.id && $0.enabled }.count, secrets: m.manifest.secrets)
    }

    public func adminModules() async throws -> [AdminModule] {
        try await gate()
        try viewer(superadmin: true)
        applyFinishedJobs()
        return db.modules.map(adminModule)
    }

    public func keptModules() async throws -> [KeptModule] {
        try await gate()
        try viewer(superadmin: true)
        applyFinishedJobs()
        let ids = Set(db.switches.map(\.module).filter { id in !db.modules.contains { $0.id == id } })
        return ids.sorted().map { id in
            KeptModule(id: id, keptIn: Set(db.switches.filter { $0.module == id }.map(\.account)).count)
        }
    }

    private static func isReleaseTag(_ s: String) -> Bool {
        s.hasPrefix("v") && isVersion(String(s.dropFirst()))
    }

    private static func isVersion(_ s: String) -> Bool {
        let parts = s.split(separator: ".", omittingEmptySubsequences: false)
        return parts.count == 3 && parts.allSatisfy { p in
            !p.isEmpty && p.allSatisfy(\.isASCII) && p.allSatisfy(\.isNumber) && (p == "0" || !p.hasPrefix("0"))
        }
    }

    private static func above(_ a: String, _ b: String) -> Bool {
        let x = a.split(separator: ".").map { Int($0) ?? 0 }, y = b.split(separator: ".").map { Int($0) ?? 0 }
        for i in 0..<3 where x[i] != y[i] { return x[i] > y[i] }
        return false
    }

    public func release(moduleID: String, refresh: Bool) async throws -> ModuleRelease {
        try await gate()
        try viewer(superadmin: true)
        applyFinishedJobs()
        guard let m = db.modules.first(where: { $0.id == moduleID }) else { throw fail(404, "not_found", "no such module") }
        let tags = catalog.releases[m.repo] ?? []
        let installed = ReleaseRef(commit: m.commit, tag: m.tag ?? tags.first { $0.commit == m.commit }?.tag,
                                   version: m.manifest.version)
        if db.scenario == .trouble {
            return ModuleRelease(module: m.id, state: .unknown, update: false, installed: installed,
                                 message: "git clone: unable to access https://github.com/", checkedAt: now())
        }
        guard let latest = tags.first else {
            let head = FakeData.commitOf("\(m.repo)@main")
            return ModuleRelease(module: m.id, state: .noReleases, update: head != m.commit, installed: installed,
                                 latest: ReleaseRef(commit: head, branch: "main"), checkedAt: now())
        }
        let version = String(latest.tag.dropFirst())
        let update = latest.commit != m.commit && (!Self.isVersion(m.manifest.version) || Self.above(version, m.manifest.version))
        return ModuleRelease(module: m.id, state: update ? .update : .latest, update: update, installed: installed,
                             latest: ReleaseRef(commit: latest.commit, tag: latest.tag, version: version,
                                                url: "https://\(m.repo)/releases/tag/\(latest.tag)"),
                             checkedAt: now())
    }

    private static func matchAllow(_ entry: String, repo: String, ref: String) -> Bool {
        let parts = entry.split(separator: "@", maxSplits: 1).map(String.init)
        let pattern = parts[0].lowercased(), r = repo.lowercased()
        let repoOK = pattern.hasSuffix("/*") ? r.hasPrefix(String(pattern.dropLast())) : pattern == r
        let refs = parts.count > 1 ? parts[1].split(separator: ",").map(String.init) : ["main"]
        return repoOK && (isReleaseTag(ref) || refs.contains(ref))
    }

    public func plan(_ request: PlanRequest) async throws -> PlanResponse {
        try await gate()
        try viewer(superadmin: true)
        guard !request.repo.isEmpty else { throw fail(400, "invalid", "repo is required") }
        guard request.path.isEmpty else {
            throw fail(400, "invalid", "invalid: path must be empty: a module's hub-module.yaml and Dockerfile are at its repo's root")
        }
        let repo = request.repo, ref = request.ref.isEmpty ? "main" : request.ref
        // A repo the deployer cannot plan: it fails the way the hub reports it (502 upstream), not as a finding.
        if repo.contains("unplannable") { throw fail(502, "upstream", "the deployer did not answer") }
        guard db.allowlist.contains(where: { Self.matchAllow($0, repo: repo, ref: ref) }) else {
            return PlanResponse(allowed: false, commit: "",
                                manifest: Manifest(contract: 0, id: "", name: "", description: "", version: "",
                                                   http: .init(port: 0, health: "", mcp: "")),
                                problems: [Problem(code: "allowlist", message: "\(repo) is not in the allowlist", fatal: true)])
        }
        let manifest = catalog.known[repo] ?? catalog.generic(repo)
        var problems: [Problem] = []
        if catalog.known[repo] == nil {
            problems.append(Problem(code: "egress.host", message: "egress api.example.com: the module reaches the internet",
                                    fatal: false))
        }
        if repo.contains("fatal") {
            problems.append(Problem(code: "manifest.tools", message: "tools: at least one tool is required", fatal: true))
            problems.append(Problem(code: "manifest.http.health", message: "http.health: must start with /", fatal: true))
        }
        if ref == "broken" {
            problems.append(Problem(code: "manifest.tools", message: "tools: at least one tool is required", fatal: true))
        }
        if Self.isReleaseTag(ref) {
            guard let rel = (catalog.releases[repo] ?? []).first(where: { $0.tag == ref }) else {
                return PlanResponse(allowed: true, commit: "", manifest: manifest,
                                    problems: [Problem(code: "source.ref", message: "ref not found: \(repo) has no tag \(ref)",
                                                       fatal: true)])
            }
            var man = manifest
            man.version = String(ref.dropFirst())
            return PlanResponse(allowed: true, commit: rel.commit, tag: ref, manifest: man, problems: problems)
        }
        return PlanResponse(allowed: true, commit: FakeData.commitOf("\(repo)@\(ref)"), manifest: manifest,
                            problems: problems)
    }

    private static let jobSteps: [String: [String]] = [
        "deploy": ["fetch", "build", "sandbox", "swap"], "rollback": ["rollback", "start"], "start": ["start"],
        "stop": ["stop"], "remove": ["stop", "remove"], "wipe": ["wipe"],
        "clean": ["images_dangling", "images_stack_old", "build_cache"],
    ]

    func startJob(_ module: String, _ kind: String, _ effect: MEffect, fail failAt: String? = nil) -> Job {
        let j = MJob(id: "job_\(Self.rand(8))", module: module, kind: kind, steps: Self.jobSteps[kind] ?? [kind],
                     started: now(), fail: failAt, effect: effect)
        db.jobs.append(j)
        return jobOut(db.jobs.count - 1)
    }

    /// A job as the deployer shows it at `now`; a job that just succeeded takes effect.
    func jobOut(_ index: Int) -> Job {
        let j = db.jobs[index]
        let elapsed = now().timeIntervalSince(j.started)
        let failIndex = j.fail.flatMap { j.steps.firstIndex(of: $0) }
        let current = Int(elapsed / Self.stepSeconds)
        let finished = failIndex.map { current > $0 } ?? (current >= j.steps.count)
        let failed = finished && failIndex != nil
        if finished && !failed && !j.applied { apply(index) }
        let steps = j.steps.enumerated().map { i, name -> JobStep in
            var state: JobState = .queued
            if i < current { state = .succeeded }
            if i == current { state = .running }
            if failed, let f = failIndex {
                if i == f { state = .failed } else if i > f { state = .queued }
            }
            if finished && !failed { state = .succeeded }
            return JobStep(name: name, state: state,
                           detail: state == .failed ? "tools/list does not match the manifest" : nil)
        }
        var lines = ["#1 [internal] load build definition from Dockerfile",
                     "#2 [internal] load metadata for gcr.io/distroless/static:nonroot"]
        if current >= 2 || finished {
            lines += ["#9 exporting to image", "#9 naming to fh-mod-\(j.module):\(FakeData.commitOf(j.module).prefix(12)) done"]
        }
        if failed {
            lines += ["conformance: tools/list: \"status\" is in the manifest but not served",
                      "sandbox: the module failed its checks; the old version keeps running"]
        }
        let state: JobState = finished ? (failed ? .failed : .succeeded) : (elapsed < 0.3 ? .queued : .running)
        let end = finished ? j.started.addingTimeInterval(Self.stepSeconds * Double((failIndex.map { $0 + 1 }) ?? j.steps.count)) : nil
        return Job(id: j.id, module: j.module, kind: j.kind, state: state, steps: steps,
                   logTail: j.kind == "deploy" ? lines.joined(separator: "\n") : "", startedAt: j.started, finishedAt: end)
    }

    /// Lets every job that has finished by now take effect.
    func applyFinishedJobs() {
        for i in db.jobs.indices where !db.jobs[i].applied { _ = jobOut(i) }
    }

    private func apply(_ index: Int) {
        db.jobs[index].applied = true
        let j = db.jobs[index]
        let mi = db.modules.firstIndex { $0.id == j.module }
        switch j.effect {
        case let .deploy(repo, path, commit, tag, manifest):
            if let mi {
                db.modules[mi].prevCommit = db.modules[mi].commit
                db.modules[mi].prevTag = db.modules[mi].tag
                db.modules[mi].commit = commit
                db.modules[mi].tag = tag
                db.modules[mi].repo = repo
                db.modules[mi].path = path
                db.modules[mi].manifest = manifest
                db.modules[mi].state = .running
                db.modules[mi].deployedAt = now()
            } else {
                db.modules.append(MModule(id: j.module, repo: repo, path: path, commit: commit, tag: tag, state: .running,
                                          deployedAt: now(), visibility: Visibility(all: false), manifest: manifest))
            }
            audit("module.deploy", target: j.module)
        case .state(let to):
            guard let mi else { return }
            db.modules[mi].state = to
            audit(to == .running ? "module.start" : "module.stop", target: j.module)
        case .rollback:
            guard let mi else { return }
            if let prev = db.modules[mi].prevCommit {
                let (commit, tag) = (db.modules[mi].commit, db.modules[mi].tag)
                db.modules[mi].commit = prev
                db.modules[mi].tag = db.modules[mi].prevTag
                db.modules[mi].prevCommit = commit
                db.modules[mi].prevTag = tag
            }
            db.modules[mi].state = .running
            db.modules[mi].deployedAt = now()
            audit("module.rollback", target: j.module)
        case .remove(let wipe):
            db.modules.removeAll { $0.id == j.module }
            db.grants.removeAll { $0.module == j.module }
            if wipe { db.switches.removeAll { $0.module == j.module } }
            audit("module.remove", target: j.module)
        case .wipe:
            db.switches.removeAll { $0.module == j.module }
            audit("module.remove.done", target: j.module)
        case .clean:
            #if !os(watchOS)
            applyClean()
            #else
            break
            #endif
        }
    }

    private func jobRunning(_ module: String) -> Bool {
        db.jobs.indices.contains { db.jobs[$0].module == module && jobOut($0).finishedAt == nil }
    }

    public func deploy(moduleID: String, _ request: DeployRequest) async throws -> Job {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        let hex = Set("0123456789abcdef")
        guard !request.repo.isEmpty, request.commit.count == 40, request.commit.allSatisfy({ hex.contains($0) }) else {
            throw fail(400, "invalid", "repo and a 40-character commit are required")
        }
        guard request.path.isEmpty else {
            throw fail(400, "invalid", "invalid: path must be empty: a module's hub-module.yaml and Dockerfile are at its repo's root")
        }
        if let tag = request.tag, !Self.isReleaseTag(tag) {
            throw fail(400, "invalid", "tag \(tag) is not a release tag vMAJOR.MINOR.PATCH")
        }
        if jobRunning(moduleID) { throw fail(409, "conflict", "a job is running for this module") }
        if let cur = db.modules.first(where: { $0.id == moduleID }), cur.commit == request.commit, cur.path.isEmpty {
            throw fail(409, "conflict", "conflict: already installed: \(cur.id) runs commit \(request.commit.prefix(12))")
        }
        var manifest = catalog.known[request.repo] ?? catalog.generic(request.repo)
        if let tag = request.tag { manifest.version = String(tag.dropFirst()) }
        return startJob(moduleID, "deploy", .deploy(repo: request.repo, path: "", commit: request.commit, tag: request.tag,
                                                    manifest: manifest),
                        fail: request.repo.contains("broken") ? "sandbox" : nil)
    }

    private func simpleJob(_ moduleID: String, _ action: String) throws -> Job {
        guard let m = db.modules.first(where: { $0.id == moduleID }) else { throw fail(404, "not_found", "no such module") }
        switch action {
        case "start": return startJob(m.id, "start", .state(.running))
        case "stop": return startJob(m.id, "stop", .state(.stopped))
        default:
            guard m.prevCommit != nil else { throw fail(409, "conflict", "there is no previous version") }
            return startJob(m.id, "rollback", .rollback)
        }
    }

    public func rollback(moduleID: String) async throws -> Job {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        applyFinishedJobs()
        return try simpleJob(moduleID, "rollback")
    }

    public func start(moduleID: String) async throws -> Job {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        applyFinishedJobs()
        return try simpleJob(moduleID, "start")
    }

    public func stop(moduleID: String) async throws -> Job {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        applyFinishedJobs()
        return try simpleJob(moduleID, "stop")
    }

    public func removeModule(id: String, data: ModuleDataChoice, confirm: String?) async throws -> Job? {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        applyFinishedJobs()
        guard db.modules.contains(where: { $0.id == id }) else {
            // A module the registry lacks: only its kept data can be wiped, with the id typed.
            guard data == .wipe else { throw fail(404, "not_found", "no such module") }
            guard confirm == id else { throw fail(400, "invalid", "confirm must equal the module id") }
            guard db.switches.contains(where: { $0.module == id }) else { return nil }
            return startJob(id, "wipe", .wipe)
        }
        return startJob(id, "remove", .remove(wipe: data == .wipe))
    }

    public func setSecrets(moduleID: String, values: [String: String]) async throws {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        guard db.modules.contains(where: { $0.id == moduleID }) else { throw fail(404, "not_found", "no such module") }
        let ok = values.keys.allSatisfy { k in
            guard let f = k.first, f.isASCII, f.isUppercase, k.count <= 64 else { return false }
            return k.allSatisfy { $0.isASCII && ($0.isUppercase || $0.isNumber || $0 == "_") }
        }
        guard !values.isEmpty, ok else { throw fail(400, "invalid", "bad secret name") }
        audit("module.secrets", target: moduleID, detail: ["names": values.keys.sorted().joined(separator: ",")])
    }

    public func setVisibility(moduleID: String, _ visibility: Visibility) async throws -> AdminModule {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        guard let i = db.modules.firstIndex(where: { $0.id == moduleID }) else {
            throw fail(404, "not_found", "no such module")
        }
        db.modules[i].visibility = Visibility(all: visibility.all, accounts: visibility.all ? [] : visibility.accounts)
        audit("module.visibility", target: moduleID)
        return adminModule(db.modules[i])
    }

    public func job(id: String) async throws -> Job {
        try await gate()
        try viewer(superadmin: true)
        guard let i = db.jobs.firstIndex(where: { $0.id == id }) else { throw fail(404, "not_found", "no such job") }
        return jobOut(i)
    }

    public func allowlist() async throws -> Allowlist {
        try await gate()
        try viewer(superadmin: true)
        return Allowlist(patterns: db.allowlist)
    }

    public func alerts() async throws -> [ModuleAlert] {
        try await gate()
        try viewer(superadmin: true)
        return db.alerts
    }

    private func telegramOut() -> TelegramSettings {
        TelegramSettings(chatID: db.telegram.chatID, tokenSet: !db.telegram.token.isEmpty, watched: db.watched)
    }

    public func telegramSettings() async throws -> TelegramSettings {
        try await gate()
        try viewer(superadmin: true)
        return telegramOut()
    }

    public func updateTelegramSettings(_ update: TelegramUpdate) async throws -> TelegramSettings {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        if let w = update.watched, !w.allSatisfy(Self.isModuleID) {
            throw fail(400, "invalid", "watched must hold module ids")
        }
        if let c = update.chatID, !c.isEmpty, !Self.isChatID(c) {
            throw fail(400, "invalid", "chat_id must be a numeric chat id or an @channel")
        }
        if let t = update.token, !t.isEmpty, !Self.isBotToken(t) {
            throw fail(400, "invalid", "token must be a Telegram bot token")
        }
        var fields: [String] = []
        if let c = update.chatID {
            db.telegram.chatID = c
            fields.append("chat_id")
        }
        if let t = update.token {
            db.telegram.token = t
            fields.append("token")
        }
        if !fields.isEmpty { audit("alerts.telegram", target: "telegram", detail: ["fields": fields.joined(separator: ",")]) }
        if let w = update.watched {
            let next = Array(Set(w)).sorted()
            if next != db.watched {
                db.watched = next
                audit("alerts.watched", target: "alerts", detail: ["modules": next.joined(separator: ",")])
            }
        }
        return telegramOut()
    }

    public func testTelegram() async throws {
        try await gate()
        try viewer(superadmin: true)
        guard !db.telegram.token.isEmpty, !db.telegram.chatID.isEmpty else {
            throw fail(400, "invalid", "set the bot token and the chat id first")
        }
    }

    private static func isModuleID(_ s: String) -> Bool {
        guard let f = s.first, f.isASCII, f.isLowercase, (2...31).contains(s.count) else { return false }
        return s.allSatisfy { $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "-") }
    }

    private static func isChatID(_ s: String) -> Bool {
        if s.hasPrefix("@") {
            let rest = s.dropFirst()
            return (5...32).contains(rest.count) && rest.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "_") }
        }
        let digits = s.hasPrefix("-") ? s.dropFirst() : Substring(s)
        return (1...20).contains(digits.count) && digits.allSatisfy { $0.isASCII && $0.isNumber }
    }

    private static func isBotToken(_ s: String) -> Bool {
        let parts = s.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
        guard parts.count == 2, (1...20).contains(parts[0].count), parts[0].allSatisfy({ $0.isASCII && $0.isNumber }),
              (1...100).contains(parts[1].count)
        else { return false }
        return parts[1].allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "_" || $0 == "-") }
    }
}

private extension Data {
    /// base64url without padding.
    var base64URL: String {
        base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// Reads base64url, with or without padding.
    init?(base64URL s: String) {
        var b = s.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        while b.count % 4 != 0 { b += "=" }
        self.init(base64Encoded: b)
    }
}
