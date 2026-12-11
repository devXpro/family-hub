import Foundation
import Testing
@testable import HubKit

@Suite("HubClient: request building and sessions")
struct HubClientTests {
    /// A client on a stub that records every request and answers `answer`.
    func client(store: InMemorySessionStore = InMemorySessionStore(), personID: String? = nil,
                answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) -> (HubClient, RequestLog, HubOrigin) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: personID, configuration: config)
        return (c, log, origin)
    }

    func signedInStore(_ origin: HubOrigin? = nil) -> (InMemorySessionStore, String) {
        (InMemorySessionStore(), "per_alice22222222222")
    }

    @Test func theSessionConfigurationKeepsNoCookies() async {
        let (c, _, _) = client { _, _ in .answer(.noContent) }
        let cfg = c.sessionConfiguration
        #expect(cfg.httpShouldSetCookies == false)
        #expect(cfg.httpCookieStorage == nil)
        #expect(cfg.httpCookieAcceptPolicy == .never)
        #expect(cfg.urlCache == nil)
    }

    @Test func aGetSendsTheUserAgentAndNoCSRFHeaderOrCredentialWhenSignedOut() async throws {
        let (c, log, origin) = client { _, _ in .answer(.json(200, #"{"patterns":["github.com/example/hello@main"]}"#)) }
        _ = try await c.allowlist()
        let (r, _) = try #require(log.last)
        #expect(r.httpMethod == "GET")
        #expect(r.url?.absoluteString == "\(origin.string)/api/admin/allowlist")
        #expect(r.value(forHTTPHeaderField: "User-Agent") == "FamilyHub/1.0.0 (iPhone; iOS 26.1)")
        #expect(r.value(forHTTPHeaderField: "Accept") == "application/json")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == nil)
        #expect(r.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(r.value(forHTTPHeaderField: "Cookie") == nil)
        #expect(r.value(forHTTPHeaderField: "Origin") == nil)
    }

    @Test func aSignInKeepsTheTokenAndEveryLaterRequestSendsIt() async throws {
        let store = InMemorySessionStore()
        let (c, log, origin) = client(store: store) { r, _ in
            switch r.url!.path {
            case "/api/auth/login/finish": .answer(.json(200, signedInJSON(token: tokenA)))
            case "/api/me": .answer(.json(200, #"{"person":{"id":"per_alice22222222222","name":"Alice","role":"owner","superadmin":true},"account":{"id":"acc_family2222222222","name":"The Example Family"},"step_up_until":null}"#))
            default: .answer(.noContent)
            }
        }
        let credential = Data(#"{"id":"abc","rawId":"abc","type":"public-key","response":{"clientDataJSON":"e30"}}"#.utf8)
        let signedIn = try await c.loginFinish(credential: credential)
        #expect(signedIn.person.name == "Alice")
        #expect(signedIn.session?.id == "ses_phone22222222222")

        // The finish: no credential header yet, the CSRF header, the credential verbatim, the header transport.
        let (finish, body) = try #require(log.last)
        #expect(finish.httpMethod == "POST")
        #expect(finish.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(finish.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(finish.value(forHTTPHeaderField: "Authorization") == nil)
        let json = jsonObject(body)
        #expect(json["session_transport"] as? String == "header")
        let cred = try #require(json["credential"] as? [String: Any])
        #expect(cred["id"] as? String == "abc")
        #expect((cred["response"] as? [String: Any])?["clientDataJSON"] as? String == "e30")

        // Kept in the store under (origin, person).
        let saved = try #require(try store.session(origin: origin, personID: "per_alice22222222222"))
        #expect(saved.token == tokenA)
        #expect(saved.sessionID == "ses_phone22222222222")
        #expect(!saved.description.contains(tokenA))

        _ = try await c.me()
        let (me, _) = try #require(log.last)
        #expect(me.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")

        // A new client for the saved hub picks the session up.
        let (origin2, config2) = (origin, c.sessionConfiguration)
        let again = HubClient(origin: origin2, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                              personID: "per_alice22222222222", configuration: config2)
        #expect(await again.currentSession()?.token == tokenA)
    }

    @Test func aSignInWithoutAUsableSessionIsABadAnswer() async throws {
        let (c, _, _) = client { _, _ in
            .answer(.json(200, #"{"person":{"id":"per_a","name":"A","role":"owner","superadmin":false},"account":{"id":"acc_a","name":"F"}}"#))
        }
        let err = await #expect(throws: HubError.self) { try await c.loginFinish(credential: Data("{}".utf8)) }
        #expect(err?.code == .badAnswer)
        #expect(await c.currentSession() == nil)
    }

    @Test func writesSendTheCSRFHeaderAndAnEmptyObjectWhenThereIsNoBody() async throws {
        let store = InMemorySessionStore()
        let (c, log, origin) = client(store: store) { _, _ in .answer(.noContent) }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let signed = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                               personID: "per_a", configuration: c.sessionConfiguration)
        try await signed.setModuleEnabled(id: "school", enabled: true)
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "POST")
        #expect(r.url?.path == "/api/account/modules/school/enable")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")
        #expect(String(decoding: body, as: UTF8.self) == "{}")

        try await signed.deleteInvite(id: "inv/../x")
        let (d, dbody) = try #require(log.last)
        #expect(d.httpMethod == "DELETE")
        #expect(d.url?.absoluteString.hasSuffix("/api/account/invites/inv%2F..%2Fx") == true)
        #expect(d.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(dbody.isEmpty)

        _ = try? await signed.putSetup(moduleID: "school", values: ["login": "bella", "API_TOKEN": "x"])
        let (p, pbody) = try #require(log.last)
        #expect(p.httpMethod == "PUT")
        // The keys of a map pass unchanged: no key strategy turns API_TOKEN into something else.
        #expect(String(decoding: pbody, as: UTF8.self) == #"{"values":{"API_TOKEN":"x","login":"bella"}}"#)
    }

    @Test func noSessionDropsTheStoredToken() async throws {
        let store = InMemorySessionStore()
        let (c0, _, origin) = client(store: store) { _, _ in .answer(.json(401, #"{"error":"no_session","message":"no session"}"#)) }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: c0.sessionConfiguration)
        let err = await #expect(throws: HubError.self) { _ = try await c.me() }
        #expect(err?.code == .noSession)
        #expect(err?.needsSignIn == true)
        #expect(await c.currentSession() == nil)
        #expect(try store.session(origin: origin, personID: "per_a") == nil)
    }

    @Test func stepUpRequiredIsPassedOnAndKeepsTheSession() async throws {
        let store = InMemorySessionStore()
        let (c0, _, origin) = client(store: store) { _, _ in
            .answer(.json(403, #"{"error":"step_up_required","message":"this needs a fresh passkey"}"#))
        }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: c0.sessionConfiguration)
        let err = await #expect(throws: HubError.self) { _ = try await c.createDeviceLink() }
        #expect(err?.needsStepUp == true)
        #expect(await c.currentSession()?.token == tokenA)
    }

    @Test func rotationsReplaceTheToken() async throws {
        let store = InMemorySessionStore()
        let (c0, _, origin) = client(store: store) { r, _ in
            .answer(.json(200, #"{"session":{"id":"ses_phone33333333333","token":"\#(tokenB)","kind":"app","expires_at":"2026-12-15T16:40:00.000Z","idle_timeout_seconds":43200}}"#))
        }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: c0.sessionConfiguration)
        try await c.revokeOtherSessions()
        #expect(await c.currentSession()?.token == tokenB)
        #expect(try store.session(origin: origin, personID: "per_a")?.sessionID == "ses_phone33333333333")
        try await c.deletePasskey(id: "pk_old")
        #expect(await c.currentSession()?.token == tokenB)
    }

    @Test func endingTheCurrentSessionOrLoggingOutForgetsIt() async throws {
        let store = InMemorySessionStore()
        let (c0, log, origin) = client(store: store) { _, _ in .answer(.noContent) }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: c0.sessionConfiguration)
        try await c.deleteSession(id: "ses_other")
        #expect(await c.currentSession() != nil)
        try await c.deleteSession(id: "ses_a")
        #expect(await c.currentSession() == nil)
        #expect(store.all.isEmpty)

        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c2 = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                           personID: "per_a", configuration: c0.sessionConfiguration)
        try await c2.logout()
        let (r, _) = try #require(log.last)
        #expect(r.url?.path == "/api/auth/logout")
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")
        #expect(await c2.currentSession() == nil)
        #expect(store.all.isEmpty)
    }

    @Test func aBeginAnswersTheOptionsVerbatim() async throws {
        let (c, log, _) = client { _, _ in
            .answer(.json(200, #"{"options":{"challenge":"Y2hhbGxlbmdl","rpId":"hub.example.org","allowCredentials":[],"timeout":300000,"userVerification":"required"}}"#))
        }
        let opts = try await c.loginBegin()
        let obj = jsonObject(opts.json)
        #expect(obj["challenge"] as? String == "Y2hhbGxlbmdl")
        #expect(obj["rpId"] as? String == "hub.example.org")
        #expect(obj["timeout"] as? Int == 300000)
        let (r, body) = try #require(log.last)
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(String(decoding: body, as: UTF8.self) == "{}")

        _ = try await c.registerBegin(token: "tok", name: "Bella", accountName: nil)
        let (_, rbody) = try #require(log.last)
        #expect(jsonObject(rbody) as NSDictionary == ["token": "tok", "name": "Bella"] as NSDictionary)
    }

    @Test func listsTheHubSendsAsNullAreEmpty() async throws {
        let (c, _, _) = client { _, _ in .answer(.json(200, "null")) }
        #expect(try await c.passkeys().isEmpty)
        #expect(try await c.connections().isEmpty)
        #expect(try await c.moduleIcons().isEmpty)
        #expect(try await c.accountAudit().isEmpty)
    }

    @Test func theAuditAlsoComesWrapped() async throws {
        let (c, log, _) = client { _, _ in
            .answer(.json(200, #"{"entries":[{"id":"a1","at":"2026-12-08T16:40:00.000Z","action":"auth.login","actor":null,"detail":null}]}"#))
        }
        let list = try await c.adminAudit(before: "a9", limit: 20)
        #expect(list.map(\.id) == ["a1"])
        let (r, _) = try #require(log.last)
        let q = URLComponents(url: r.url!, resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(q.contains(URLQueryItem(name: "before", value: "a9")))
        #expect(q.contains(URLQueryItem(name: "limit", value: "20")))
    }

    @Test func removeModuleAnswersNilOn204AndTheJobOtherwise() async throws {
        let (c, log, _) = client { r, _ in
            r.url!.path.hasSuffix("/weather")
                ? .answer(.noContent)
                : .answer(.json(200, #"{"id":"job_1","module":"hello","kind":"remove","state":"queued","steps":null,"log_tail":"","started_at":"2026-12-08T16:40:00.123456789Z"}"#))
        }
        #expect(try await c.removeModule(id: "weather", data: .wipe, confirm: "weather") == nil)
        let (r, body) = try #require(log.last)
        #expect(r.url?.query == "data=wipe")
        #expect(jsonObject(body)["confirm"] as? String == "weather")
        let job = try #require(try await c.removeModule(id: "hello", data: .keep, confirm: nil))
        #expect(job.state == .queued)
        #expect(job.steps.isEmpty)
    }

    @Test func tabPinsAreReadAndWrittenThroughTheMeTabsRoutes() async throws {
        let (c, log, _) = client { r, _ in
            r.httpMethod == "GET"
                ? .answer(.json(200, #"{"modules":[{"id":"notes","name":"Hello notes","pinned":false},{"id":"diary","name":"Diary","pinned":true}]}"#))
                : .answer(.noContent)
        }
        let pins = try await c.tabPins()
        #expect(pins == [TabPin(id: "notes", name: "Hello notes", pinned: false),
                         TabPin(id: "diary", name: "Diary", pinned: true)])
        #expect(log.last?.0.url?.path == "/api/me/tabs")
        try await c.setTabPin(moduleID: "notes", pinned: true)
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "PUT")
        #expect(r.url?.path == "/api/me/tabs/notes")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(String(decoding: body, as: UTF8.self) == #"{"pinned":true}"#)
        try await c.setTabPin(moduleID: "a/b", pinned: false)
        #expect(log.last?.0.url?.absoluteString.hasSuffix("/api/me/tabs/a%2Fb") == true)
        #expect(String(decoding: try #require(log.last).1, as: UTF8.self) == #"{"pinned":false}"#)
    }

    @Test func aPinOfAModuleThatIsNotThereIsNotFound() async throws {
        let (c, _, _) = client { _, _ in .answer(.json(404, #"{"error":"not_found","message":"no such module"}"#)) }
        let err = await #expect(throws: HubError.self) { try await c.setTabPin(moduleID: "ghost", pinned: true) }
        #expect(err?.code == .notFound)
    }

    @Test func iconsComeAsPNGBytesByTheirVersionedURL() async throws {
        let png = Data([0x89, 0x50, 0x4E, 0x47])
        let (c, log, _) = client { r, _ in
            r.url!.path == "/api/account/icons/school"
                ? .answer(.init(status: 200, headers: ["Content-Type": "image/png"], body: png))
                : .answer(.html(200))
        }
        #expect(try await c.moduleIcon(id: "school", hash: "98f7e2d3ca0c09d2") == png)
        #expect(log.last?.0.url?.query == "v=98f7e2d3ca0c09d2")
        let err = await #expect(throws: HubError.self) { _ = try await c.moduleIcon(id: "hello", hash: "x") }
        #expect(err?.code == .badAnswer)
    }

    @Test func tokenInfoTypesTheNewKinds() async throws {
        let (c, log, _) = client { _, _ in
            .answer(.json(200, #"{"kind":"recovery","name":"Bella","account_name":"The Example Family","issued_by":"Alice"}"#))
        }
        let info = try await c.tokenInfo(token: "t")
        #expect(info.kind == .recovery)
        #expect(info.issuedBy == "Alice")
        #expect(log.last?.0.value(forHTTPHeaderField: "Authorization") == nil)
    }
}

@Suite("ClientIdentity: the User-Agent grammar")
struct ClientIdentityTests {
    func matches(_ ua: String) -> Bool {
        ua.range(of: ClientIdentity.serverPattern, options: .regularExpression) != nil
    }

    @Test func theFamilyHubUserAgent() {
        let id = ClientIdentity(version: "1.0.0", model: "iPhone", systemVersion: "26.1")
        #expect(id.userAgent == "FamilyHub/1.0.0 (iPhone; iOS 26.1)")
        #expect(matches(id.userAgent))
    }

    @Test(arguments: [
        ("1.0 (build 7)", "iPhone; 17,1", "26.1"),
        ("", "", ""),
        (String(repeating: "9", count: 50), String(repeating: "m", count: 60), String(repeating: "1", count: 60)),
        ("2.0.0-beta+3", "iPhone 18 Pro (Max)", "27.0 (b)"),
        ("1.0", "Айфон", "26"),
    ])
    func anyValuesStillParse(version: String, model: String, system: String) {
        let id = ClientIdentity(version: version, model: model, systemVersion: system)
        #expect(matches(id.userAgent), "\(id.userAgent)")
        #expect(id.userAgent.allSatisfy { $0.isASCII })
    }

    /// The server takes only letters, digits, space, `.`, `,`, `_` and `-` in `<model>`, `<system>` and
    /// `<system version>`: whatever the device reports, the app sends nothing else.
    @Test(arguments: [
        "iPhone; 17,1", "iPhone 18 Pro (Max)", "Айфон", "iPhone\tPro\r\nX", "a/b\\c:d*e?f\"g<h>i|j", "iPhone 😀", "é",
        "iPhone%20Pro", "iPad_(7th gen), 10.2-inch",
    ])
    func theFreePartsUseOnlyTheSafeCharacters(value: String) {
        let id = ClientIdentity(version: "1.0.0", model: value, system: value, systemVersion: value)
        let safe = Set("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 .,_-")
        for part in [id.model, id.system, id.systemVersion] {
            #expect(!part.isEmpty && part.count <= 40)
            #expect(part.allSatisfy { safe.contains($0) }, "\(part)")
        }
        #expect(matches(id.userAgent), "\(id.userAgent)")
        let inside = id.userAgent.drop { $0 != "(" }.dropFirst().dropLast()
        #expect(inside.allSatisfy { safe.contains($0) || $0 == ";" }, "\(id.userAgent)")
    }

    @Test func aSafeValueIsKeptAsItIs() {
        let id = ClientIdentity(version: "1.0.0", model: "iPad, 7th gen_2", system: "iPadOS", systemVersion: "26.1-beta.2")
        #expect(id.userAgent == "FamilyHub/1.0.0 (iPad, 7th gen_2; iPadOS 26.1-beta.2)")
    }

    @Test func aBadProductIsCleaned() {
        let id = ClientIdentity(product: "-Family Hub!", version: "1", model: "iPad", systemVersion: "26")
        #expect(matches(id.userAgent))
        #expect(id.product.first?.isLetter == true || id.product.first?.isNumber == true)
    }
}
