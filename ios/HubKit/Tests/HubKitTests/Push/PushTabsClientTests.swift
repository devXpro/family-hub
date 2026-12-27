import Foundation
@testable import HubKit
import Testing

/// The session calls of pushes and tabs: every request's method, path, headers and body against a stub, the answers'
/// models, and the error mappings.
@Suite("HubClient: devices, switches and tabs")
struct PushTabsClientTests {
    /// A signed-in client on a stub that records every request and answers `answer`.
    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) throws
        -> (HubClient, RequestLog) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        let store = InMemorySessionStore()
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: config)
        return (c, log)
    }

    static let device = #"{"id":"dAlice-iPhone-000001","platform":"ios","name":"iPhone","ring":true,"alerts":true,"created_at":"2026-12-10T09:00:00.000Z","last_used_at":"2026-12-10T09:30:00.000Z"}"#

    /// The request as the hub sees it.
    func expectSigned(_ r: URLRequest, _ method: String, _ path: String, write: Bool) {
        #expect(r.httpMethod == method)
        #expect(r.url?.path(percentEncoded: true) == path)
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")
        #expect(r.value(forHTTPHeaderField: "User-Agent") == "FamilyHub/1.0.0 (iPhone; iOS 26.1)")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == (write ? "1" : nil))
        #expect(r.value(forHTTPHeaderField: "Origin") == nil)
    }

    // MARK: Devices

    @Test func registeringADeviceSendsTheEntrysRegistrationAndReadsTheSecret() async throws {
        let (c, log) = try client { _, _ in
            .answer(.json(201, #"{"device":\#(Self.device),"secret":"\#(String(repeating: "s", count: 43))"}"#))
        }
        let entry = try #require(PushDeviceEntry(deviceID: "dAlice-iPhone-000001", origin: HubOrigin("https://hub.example.com")!,
                                                 personID: "per_a", platform: .ios, sealKey: Data(repeating: 7, count: 32)))
        let reg = DeviceRegistration(entry: entry, bundle: "com.devxpro.familyhub", env: .production,
                                     voipToken: Data([0xAB, 0x01]), alertToken: Data([0x00, 0xFF]))
        let answer = try await c.registerDevice(id: entry.deviceID, reg)
        #expect(answer.secret == String(repeating: "s", count: 43))
        #expect(answer.device.id == "dAlice-iPhone-000001")
        #expect(answer.device.alerts)
        #expect(answer.device.createdAt == HubJSON.parseTime("2026-12-10T09:00:00.000Z"))
        #expect(!answer.description.contains("sss"))

        let (r, body) = try #require(log.last)
        expectSigned(r, "PUT", "/api/me/devices/dAlice-iPhone-000001", write: true)
        #expect(r.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(jsonObject(body) as NSDictionary == [
            "platform": "ios", "bundle": "com.devxpro.familyhub", "env": "production", "voip_token": "ab01",
            "alert_token": "00ff", "seal_key": Data(repeating: 7, count: 32).base64EncodedString(), "name": "iPhone",
        ] as NSDictionary, "no ring: the hub keeps its value")
    }

    @Test func aWatchsRegistrationHasNoAlertTokenAndMaySetRing() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, #"{"device":\#(Self.device)}"#)) }
        let watch = PushDeviceEntry.make(origin: HubOrigin("https://hub.example.com")!, personID: "per_a",
                                         platform: .watchos)
        let answer = try await c.registerDevice(id: watch.deviceID, DeviceRegistration(
            entry: watch, bundle: "com.devxpro.familyhub.watchkitapp", env: .sandbox, voipToken: Data([1]),
            alertToken: nil, ring: false))
        #expect(answer.secret == nil, "an update of a known device")
        let body = jsonObject(try #require(log.last).1)
        #expect(body["name"] as? String == "Apple Watch")
        #expect(body["platform"] as? String == "watchos")
        #expect(body["env"] as? String == "sandbox")
        #expect(body["alert_token"] == nil)
        #expect(body["ring"] as? Bool == false)
    }

    @Test func theDeviceListPatchDeleteAndTest() async throws {
        let (c, log) = try client { r, _ in
            switch (r.httpMethod!, r.url!.path) {
            case ("GET", "/api/me/devices"): .answer(.json(200, #"{"devices":[\#(Self.device)]}"#))
            case ("PATCH", _): .answer(.json(200, #"{"device":\#(Self.device.replacingOccurrences(of: #""ring":true"#, with: #""ring":false"#))}"#))
            case ("POST", _): .answer(.json(202, #"{"id":"ntf_test1"}"#))
            default: .answer(.noContent)
            }
        }
        let list = try await c.devices()
        #expect(list.map(\.id) == ["dAlice-iPhone-000001"])
        expectSigned(try #require(log.last).0, "GET", "/api/me/devices", write: false)

        let patched = try await c.setDeviceRing(id: "dAlice-iPhone-000001", ring: false)
        #expect(patched.ring == false)
        let (p, pbody) = try #require(log.last)
        expectSigned(p, "PATCH", "/api/me/devices/dAlice-iPhone-000001", write: true)
        #expect(String(decoding: pbody, as: UTF8.self) == #"{"ring":false}"#)

        #expect(try await c.testDevice(id: "dAlice-iPhone-000001", kind: .call) == "ntf_test1")
        let (t, tbody) = try #require(log.last)
        expectSigned(t, "POST", "/api/me/devices/dAlice-iPhone-000001/test", write: true)
        #expect(String(decoding: tbody, as: UTF8.self) == #"{"kind":"call"}"#)

        try await c.deleteDevice(id: "dAlice/../x-0000000")
        let (d, dbody) = try #require(log.last)
        expectSigned(d, "DELETE", "/api/me/devices/dAlice%2F..%2Fx-0000000", write: true)
        #expect(dbody.isEmpty)
    }

    /// An Android phone (PR #14's `android`) and a platform this app does not know, among an iPhone and a watch.
    static let otherDevices = #"""
        {"id":"dAlice-Watch-0000001","platform":"watchos","name":"Apple Watch","ring":true,"alerts":false,"created_at":"2026-12-10T09:00:00.000Z"},
        {"id":"dAlice-Android-00001","platform":"android","name":"Android phone","ring":true,"alerts":true,"created_at":"2026-12-11T09:00:00.000Z","keys":{"sign":"B3DF 6SAX B3X2 OPHT","agree":"H3CZ ZIXI XBQF BK27","set_at":"2026-12-11T09:00:00.000Z"},"confirm_features":["trust"],"lang":"pl"},
        {"id":"dAlice-Future-000001","platform":"harmonyos","name":"Future phone","ring":false,"alerts":false,"created_at":"2026-12-12T09:00:00.000Z"}
        """#

    /// What the four devices of `otherDevices` and `device` decode to.
    func expectAllFour(_ list: [PushDevice]) {
        #expect(list.map(\.platform) == [.ios, .watchos, .android, .other("harmonyos")])
        #expect(list.map(\.name) == ["iPhone", "Apple Watch", "Android phone", "Future phone"])
        #expect(list.map(\.platform.isApple) == [true, true, false, false])
        #expect(list[2].alerts && list[2].ring && list[2].keys?.agree == "H3CZ ZIXI XBQF BK27")
        #expect(!list[3].alerts && !list[3].ring)
    }

    @Test func anAndroidPhoneOrAnUnknownPlatformNeverFailsTheDeviceList() async throws {
        let (c, _) = try client { _, _ in .answer(.json(200, #"{"devices":[\#(Self.device),\#(Self.otherDevices)]}"#)) }
        expectAllFour(try await c.devices())
    }

    @Test func anAndroidPhoneOrAnUnknownPlatformNeverFailsTheSettings() async throws {
        let (c, _) = try client { _, _ in
            .answer(.json(200, #"{"push":true,"modules":[{"id":"school","name":"School","kinds":["alert"]}],"devices":[\#(Self.device),\#(Self.otherDevices)]}"#))
        }
        let s = try await c.notifySettings()
        #expect(s.push && s.modules.map(\.id) == ["school"])
        expectAllFour(s.devices)
        // The snapshot keeps the settings as they came: an unknown platform is written back as the hub wrote it.
        let again = try HubJSON.decoder().decode(NotifySettings.self, from: HubJSON.encoder().encode(s))
        #expect(again == s)
        #expect(String(decoding: try HubJSON.encoder().encode(s.devices[3]), as: UTF8.self)
                    .contains(#""platform":"harmonyos""#))
    }

    @Test func aPlatformReadsAndWritesItsWireName() throws {
        for (wire, platform) in [("ios", PushPlatform.ios), ("watchos", .watchos), ("android", .android),
                                 ("visionos", .other("visionos")), ("", .other(""))] {
            #expect(PushPlatform(rawValue: wire) == platform)
            #expect(platform.rawValue == wire)
            let decoded = try HubJSON.decoder().decode([PushPlatform].self, from: Data(#"["\#(wire)"]"#.utf8))
            #expect(decoded == [platform])
        }
        #expect(PushPlatform.android.deviceName == "Android phone")
        // A device entry handed over with another platform (the watch's transfer, the Keychain) still reads.
        let entry = PushDeviceEntry.make(origin: HubOrigin("https://hub.example.com")!, personID: "per_a",
                                         platform: .other("visionos"))
        let back = try JSONDecoder().decode(PushDeviceEntry.self, from: JSONEncoder().encode(entry))
        #expect(back.platform == .other("visionos"))
    }

    @Test func anEmptyDeviceListMayBeNull() async throws {
        let (c, _) = try client { _, _ in .answer(.json(200, #"{"devices":null}"#)) }
        #expect(try await c.devices().isEmpty)
    }

    @Test(arguments: [
        ("push_off", HubErrorCode.pushOff), ("device_taken", .deviceTaken), ("too_many_devices", .tooManyDevices),
    ])
    func theDeviceAPIsConflictsAreTyped(wire: String, code: HubErrorCode) async throws {
        let (c, _) = try client { _, _ in .answer(.json(409, #"{"error":"\#(wire)","message":"no"}"#)) }
        let entry = PushDeviceEntry.make(origin: HubOrigin("https://hub.example.com")!, personID: "per_a", platform: .ios)
        let err = await #expect(throws: HubError.self) {
            _ = try await c.registerDevice(id: entry.deviceID, DeviceRegistration(
                entry: entry, bundle: "com.devxpro.familyhub", env: .production, voipToken: Data([1]), alertToken: nil))
        }
        #expect(err?.code == code)
        #expect(err?.status == 409)
        #expect(code.wire == wire)
    }

    @Test func aBrowserSessionIsForbiddenAndTooManyTestsAreRateLimited() async throws {
        let (c, _) = try client { r, _ in
            r.httpMethod == "PUT" ? .answer(.json(403, #"{"error":"forbidden","message":"an app session only"}"#))
                : .answer(.json(429, #"{"error":"rate_limited","message":"slow down"}"#, headers: ["Retry-After": "120"]))
        }
        let entry = PushDeviceEntry.make(origin: HubOrigin("https://hub.example.com")!, personID: "per_a", platform: .ios)
        let forbidden = await #expect(throws: HubError.self) {
            _ = try await c.registerDevice(id: entry.deviceID, DeviceRegistration(
                entry: entry, bundle: "com.devxpro.familyhub", env: .production, voipToken: nil, alertToken: nil))
        }
        #expect(forbidden?.code == .forbidden)
        let limited = await #expect(throws: HubError.self) { _ = try await c.testDevice(id: entry.deviceID, kind: .alert) }
        #expect(limited?.code == .rateLimited)
        #expect(limited?.retryAfter == 120)
    }

    // MARK: Switches

    @Test func theSwitchesReadAndWrite() async throws {
        let (c, log) = try client { r, _ in
            r.httpMethod == "GET" ? .answer(.json(200, """
                {"push":true,"modules":[{"id":"notes","name":"Hello notes","kinds":["alert","call","future"],"alert":false,"call":true},
                 {"id":"school","name":"School","kinds":["alert"]}],"devices":[\(Self.device)]}
                """)) : .answer(.noContent)
        }
        let s = try await c.notifySettings()
        #expect(s.push)
        #expect(s.modules.map(\.id) == ["notes", "school"])
        #expect(s.modules[0].kinds == [.alert, .call], "a kind this app does not know has no switch")
        #expect(s.modules[0].alert == false && s.modules[0].call == true)
        #expect(s.modules[1].alert && s.modules[1].call, "a switch never set is on")
        #expect(s.modules[1].declares(.alert) && !s.modules[1].declares(.call))
        #expect(s.devices.count == 1)
        expectSigned(try #require(log.last).0, "GET", "/api/me/notify", write: false)

        try await c.setNotify(moduleID: "notes", alert: false, call: nil)
        let (r, body) = try #require(log.last)
        expectSigned(r, "PUT", "/api/me/notify/notes", write: true)
        #expect(String(decoding: body, as: UTF8.self) == #"{"alert":false}"#)
        try await c.setNotify(moduleID: "notes", alert: true, call: false)
        #expect(String(decoding: try #require(log.last).1, as: UTF8.self) == #"{"alert":true,"call":false}"#)
        try await c.setNotify(moduleID: "notes", alert: nil, call: nil, confirm: false)
        #expect(String(decoding: try #require(log.last).1, as: UTF8.self) == #"{"confirm":false}"#)
    }

    @Test func pushOffSettingsDecodeWithNothingInThem() throws {
        let s = try HubJSON.decoder().decode(NotifySettings.self, from: Data(#"{"push":false,"modules":null}"#.utf8))
        #expect(!s.push && s.modules.isEmpty && s.devices.isEmpty)
    }

    // MARK: Tabs

    static let document = """
    {"version":1,"title":"Notes","refresh_after":60,"future":"ignored",
     "sections":[{"id":"today","title":"Today","footer":"Swipe to delete.","rows":[
        {"id":"n1","title":"Buy milk","subtitle":"every day at 9:00","detail":"in 2 h","emoji":"🥛",
         "badge":{"text":"new","tone":"accent"},"url":"https://example.com/n1",
         "actions":[{"id":"delete","title":"Delete","style":"destructive","confirm":"Delete the note?"},
                    {"id":"done","title":"Done"}]},
        {"id":"n2","title":"Plain","badge":{"text":"?","tone":"sparkly"},"actions":[{"id":"x","title":"X","style":"loud"}]}]},
      {"id":"later","rows":null}],
     "empty":{"title":"No notes","text":"Add one from the assistant."}}
    """

    @Test func aTabIsAskedInTheAppsLanguageAndDecodes() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, Self.document)) }
        let doc = try await c.tab(moduleID: "notes", language: "pt-BR")
        let (r, _) = try #require(log.last)
        expectSigned(r, "GET", "/api/account/modules/notes/tab", write: false)
        #expect(r.url?.query == "lang=pt-BR")

        #expect(doc.version == 1)
        #expect(doc.title == "Notes")
        #expect(doc.refreshAfter == 60)
        #expect(doc.sections.map(\.id) == ["today", "later"])
        #expect(doc.sections[1].rows.isEmpty && doc.sections[1].title == nil)
        let row = doc.sections[0].rows[0]
        #expect(row.subtitle == "every day at 9:00" && row.detail == "in 2 h" && row.emoji == "🥛")
        #expect(row.badge == TabBadge(text: "new", tone: .accent))
        #expect(row.httpsURL?.host == "example.com")
        #expect(row.actions == [TabAction(id: "delete", title: "Delete", style: .destructive, confirm: "Delete the note?"),
                                TabAction(id: "done", title: "Done")])
        let plain = doc.sections[0].rows[1]
        #expect(plain.badge?.tone == .neutral, "an unknown tone is neutral")
        #expect(plain.actions[0].style == .default, "an unknown style is the default")
        #expect(plain.url == nil && plain.httpsURL == nil)
        #expect(doc.empty == TabEmpty(title: "No notes", text: "Add one from the assistant."))
        #expect(!doc.isEmpty)

        // It encodes back to what it read (without the unknown field).
        let again = try HubJSON.decoder().decode(TabDocument.self, from: HubJSON.encoder().encode(doc))
        #expect(again == doc)
    }

    @Test func aRowsLinkIsHTTPSOnly() {
        for url in ["http://example.com", "javascript:alert(1)", "https://", "familyhub://open?hub=x"] {
            #expect(TabRow(id: "r", title: "t", url: url).httpsURL == nil, "\(url)")
        }
        #expect(TabRow(id: "r", title: "t", url: "HTTPS://example.com/a").httpsURL != nil)
    }

    @Test func anActionSendsItsIDsAndReadsTheNewDocument() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, #"{"document":\#(Self.document),"toast":"Deleted"}"#)) }
        let result = try await c.tabAction(moduleID: "notes", language: "pt-BR",
                                           TabActionRequest(section: "today", row: "n1", action: "delete"))
        #expect(result.toast == "Deleted")
        #expect(result.document?.sections.count == 2)
        let (r, body) = try #require(log.last)
        expectSigned(r, "POST", "/api/account/modules/notes/tab/action", write: true)
        #expect(r.url?.query == "lang=pt-BR", "the module answers the action in the app's language too")
        #expect(String(decoding: body, as: UTF8.self) == #"{"action":"delete","row":"n1","section":"today"}"#)
    }

    @Test func anActionWithoutADocumentMeansLoadAgain() async throws {
        let (c, _) = try client { _, _ in .answer(.json(200, "{}")) }
        let result = try await c.tabAction(moduleID: "notes", language: "ru",
                                           TabActionRequest(section: "s", row: "r", action: "a"))
        #expect(result.document == nil && result.toast == nil)
    }

    @Test func aRefusedActionCarriesTheModulesSentence() async throws {
        let (c, _) = try client { _, _ in
            .answer(.json(422, #"{"error":"action_refused","message":"This note is shared: ask Bella."}"#))
        }
        let err = await #expect(throws: HubError.self) {
            _ = try await c.tabAction(moduleID: "notes", language: "ru",
                                      TabActionRequest(section: "s", row: "r", action: "delete"))
        }
        #expect(err?.code == .actionRefused)
        #expect(err?.status == 422)
        #expect(err?.refusal == "This note is shared: ask Bella.")
        #expect(HubError(code: .upstream, message: "x").refusal == nil)
    }

    @Test(arguments: [
        (502, #"{"error":"upstream","module":"notes","reason":"tab"}"#, HubErrorCode.upstream),
        (403, #"{"error":"module_off","message":"off"}"#, .moduleOff),
        (404, #"{"error":"not_found","message":"no"}"#, .notFound),
    ])
    func aTabsFailuresMapAsTheHubsOtherModuleRoutes(status: Int, body: String, code: HubErrorCode) async throws {
        let (c, _) = try client { _, _ in .answer(.json(status, body)) }
        let err = await #expect(throws: HubError.self) { _ = try await c.tab(moduleID: "notes", language: "ru") }
        #expect(err?.code == code)
    }

    @Test func aDocumentOfAnotherShapeIsABadAnswer() async throws {
        let (c, _) = try client { _, _ in .answer(.json(200, #"{"sections":[]}"#)) }
        let err = await #expect(throws: HubError.self) { _ = try await c.tab(moduleID: "notes", language: "ru") }
        #expect(err?.code == .badAnswer)
    }

    // MARK: The defaults of HubAPI

    @Test func aHubAPIWithoutTheseCallsAnswersNotFound() async throws {
        struct Bare: HubAPI {
            func discovery() async throws -> DiscoveryFetch { .missing }
            func currentSession() async -> StoredSession? { nil }
            func forgetSession() async {}
            func tokenInfo(token: String) async throws -> TokenInfo { throw HubError.offline }
            func exchangeAppConnect(code: String, verifier: String, attestation: AppAttestation?) async throws
                -> AppConnectToken { throw HubError.offline }
            func registerBegin(token: String, name: String?, accountName: String?) async throws -> WebAuthnOptions {
                throw HubError.offline
            }
            func registerFinish(credential: Data) async throws -> SignedIn { throw HubError.offline }
            func loginBegin() async throws -> WebAuthnOptions { throw HubError.offline }
            func loginFinish(credential: Data) async throws -> SignedIn { throw HubError.offline }
            func stepUpBegin() async throws -> WebAuthnOptions { throw HubError.offline }
            func stepUpFinish(credential: Data) async throws -> StepUp { throw HubError.offline }
            func logout() async throws {}
            func me() async throws -> Me { throw HubError.offline }
            func acknowledgeRecoveryNotice() async throws {}
            func passkeys() async throws -> [Passkey] { [] }
            func passkeyBegin() async throws -> WebAuthnOptions { throw HubError.offline }
            func passkeyFinish(credential: Data, name: String?) async throws -> Passkey { throw HubError.offline }
            func renamePasskey(id: String, name: String) async throws -> Passkey { throw HubError.offline }
            func deletePasskey(id: String) async throws {}
            func revokeOtherSessions() async throws {}
            func sessions() async throws -> [SessionInfo] { [] }
            func deleteSession(id: String) async throws {}
            func deviceLinks() async throws -> [DeviceLink] { [] }
            func createDeviceLink() async throws -> CreatedLink { throw HubError.offline }
            func deleteDeviceLink(id: String) async throws {}
            func account() async throws -> Account { throw HubError.offline }
            func deleteAccount(confirm: String) async throws {}
            func deleteMe(confirm: String) async throws {}
            func createInvite(_ request: InviteRequest) async throws -> CreatedLink { throw HubError.offline }
            func deleteInvite(id: String) async throws {}
            func removeMember(id: String) async throws {}
            func createMemberRecovery(personID: String) async throws -> CreatedRecoveryLink { throw HubError.offline }
            func deleteMemberRecovery(personID: String) async throws {}
            func connections() async throws -> [Connection] { [] }
            func revokeConnection(id: String) async throws {}
            func accountAudit(before: String?, limit: Int) async throws -> [AuditEntry] { [] }
            func setModuleEnabled(id: String, enabled: Bool) async throws {}
            func setModuleAccess(id: String, access: ModuleAccess) async throws -> ModuleAccess { throw HubError.offline }
            func setup(moduleID: String) async throws -> SetupState { throw HubError.offline }
            func putSetup(moduleID: String, values: [String: String]) async throws -> SetupState { throw HubError.offline }
            func moduleStatus(id: String) async throws -> ModuleStatus { throw HubError.offline }
            func moduleIcons() async throws -> [String: String] { [:] }
            func moduleIcon(id: String, hash: String) async throws -> Data { Data() }
            func adminAccounts() async throws -> [AdminAccount] { [] }
            func createAdminAccount(name: String, ownerName: String) async throws -> AdminAccountCreated {
                throw HubError.offline
            }
            func deleteAdminAccount(id: String, confirm: String) async throws {}
            func createOwnerRecovery(personID: String) async throws -> CreatedRecoveryLink { throw HubError.offline }
            func deleteOwnerRecovery(personID: String) async throws {}
            func adminAudit(before: String?, limit: Int) async throws -> [AuditEntry] { [] }
            func adminModules() async throws -> [AdminModule] { [] }
            func keptModules() async throws -> [KeptModule] { [] }
            func release(moduleID: String, refresh: Bool) async throws -> ModuleRelease { throw HubError.offline }
            func plan(_ request: PlanRequest) async throws -> PlanResponse { throw HubError.offline }
            func deploy(moduleID: String, _ request: DeployRequest) async throws -> Job { throw HubError.offline }
            func rollback(moduleID: String) async throws -> Job { throw HubError.offline }
            func start(moduleID: String) async throws -> Job { throw HubError.offline }
            func stop(moduleID: String) async throws -> Job { throw HubError.offline }
            func removeModule(id: String, data: ModuleDataChoice, confirm: String?) async throws -> Job? { nil }
            func setSecrets(moduleID: String, values: [String: String]) async throws {}
            func setVisibility(moduleID: String, _ visibility: Visibility) async throws -> AdminModule {
                throw HubError.offline
            }
            func job(id: String) async throws -> Job { throw HubError.offline }
            func allowlist() async throws -> Allowlist { throw HubError.offline }
            func alerts() async throws -> [ModuleAlert] { [] }
            func telegramSettings() async throws -> TelegramSettings { throw HubError.offline }
            func updateTelegramSettings(_ update: TelegramUpdate) async throws -> TelegramSettings {
                throw HubError.offline
            }
            func testTelegram() async throws {}
        }
        let api: any HubAPI = Bare()
        let err = await #expect(throws: HubError.self) { _ = try await api.notifySettings() }
        #expect(err?.code == .notFound)
        await #expect(throws: HubError.self) { _ = try await api.tab(moduleID: "x", language: "en") }
        await #expect(throws: HubError.self) { try await api.deleteDevice(id: "x") }
        let form = await #expect(throws: HubError.self) {
            _ = try await api.form(moduleID: "x", formID: "f", language: "en", opener: .document("a"))
        }
        #expect(form?.code == .notFound)
        await #expect(throws: HubError.self) {
            _ = try await api.submitForm(moduleID: "x", formID: "f", language: "en",
                                         FormRequest(values: [:], opener: .document("a")))
        }
    }
}
