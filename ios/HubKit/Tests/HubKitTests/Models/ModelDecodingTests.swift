import Foundation
import Testing
@testable import HubKit

/// Decoding against JSON from NATIVE.md's examples and from the hub web's mocks (web/src/mocks).
@Suite("Models: decoding the hub's JSON")
struct ModelDecodingTests {
    func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    func t(_ s: String) -> Date { HubJSON.parseTime(s)! }

    // MARK: NATIVE.md

    @Test func signedInWithTheHeaderTransport() throws {
        let s = try decode(SignedIn.self, signedInJSON(token: tokenA))
        #expect(s.person == MePerson(id: "per_alice22222222222", name: "Alice", role: .owner, superadmin: true))
        #expect(s.account.name == "The Example Family")
        let tok = try #require(s.session)
        #expect(tok.kind == .app)
        #expect(tok.expiresAt == t("2026-12-15T16:40:00.000Z"))
        #expect(tok.idleTimeoutSeconds == 43200)
        // With the cookie transport there is no session.
        let cookie = try decode(SignedIn.self, #"{"person":{"id":"per_b","name":"Bella","role":"member","superadmin":false},"account":{"id":"acc_f","name":"F"}}"#)
        #expect(cookie.session == nil)
    }

    @Test func meWithTheRecoveryNotice() throws {
        let me = try decode(Me.self, """
        {
          "person": {"id": "per_bella33333333333", "name": "Bella", "role": "member", "superadmin": false},
          "account": {"id": "acc_family2222222222", "name": "The Example Family"},
          "step_up_until": "2026-12-08T16:45:00.000Z",
          "recovery_notice": {"at": "2026-12-08T16:40:00.000Z", "by": {"id": "per_alice22222222222", "name": "Alice"}}
        }
        """)
        #expect(me.person.role == .member)
        #expect(me.stepUpUntil == t("2026-12-08T16:45:00.000Z"))
        #expect(me.recoveryNotice?.by.name == "Alice")
        let plain = try decode(Me.self, #"{"person":{"id":"p","name":"A","role":"owner","superadmin":true},"account":{"id":"a","name":"F"},"step_up_until":null}"#)
        #expect(plain.stepUpUntil == nil && plain.recoveryNotice == nil)
    }

    @Test func meWithAPendingRecovery() throws {
        let me = try decode(Me.self, """
        {
          "person": {"id": "per_bella33333333333", "name": "Bella", "role": "member", "superadmin": false},
          "account": {"id": "acc_family2222222222", "name": "The Example Family"},
          "pending_recovery": {"created_by": {"id": "per_alice22222222222", "name": "Alice"},
                               "expires_at": "2026-12-09T16:40:00.000Z"}
        }
        """)
        #expect(me.pendingRecovery?.createdBy == PersonRef(id: "per_alice22222222222", name: "Alice"))
        #expect(me.pendingRecovery?.expiresAt == t("2026-12-09T16:40:00.000Z"))
        // Omitted when there is none.
        let plain = try decode(Me.self, #"{"person":{"id":"p","name":"A","role":"owner","superadmin":true},"account":{"id":"a","name":"F"}}"#)
        #expect(plain.pendingRecovery == nil)
    }

    @Test func theSessionsList() throws {
        let list = try decode([SessionInfo].self, """
        [
          {"id": "ses_phone22222222222", "kind": "app", "label": "Family Hub AI on iPhone", "client": "Family Hub AI",
            "platform": "iPhone", "created_at": "2026-12-08T16:40:00.000Z", "last_seen_at": "2026-12-08T17:02:00.000Z",
            "expires_at": "2026-12-15T16:40:00.000Z", "current": true},
          {"id": "ses_laptop2222222222", "kind": "browser", "label": "Chrome on Mac", "client": "Chrome", "platform": "Mac",
            "created_at": "2026-12-07T08:10:00.000Z", "last_seen_at": "2026-12-08T09:30:00.000Z",
            "expires_at": "2026-12-14T08:10:00.000Z", "current": false},
          {"id": "ses_other22222222222", "kind": "browser", "label": "Browser", "client": null, "platform": null,
            "created_at": "2026-12-07T08:10:00.000Z", "last_seen_at": "2026-12-08T09:30:00.000Z",
            "expires_at": "2026-12-14T08:10:00.000Z", "current": false}
        ]
        """)
        #expect(list.map(\.kind) == [.app, .browser, .browser])
        #expect(list[0].current && list[0].client == "Family Hub AI")
        #expect(list[2].client == nil && list[2].platform == nil)
    }

    @Test func linksAndRecovery() throws {
        let created = try decode(CreatedLink.self, #"{"id": "inv_device2222222222", "url": "https://hub.example.org/join#t=\#(tokenA)", "expires_at": "2026-12-09T16:40:00.000Z"}"#)
        #expect(created.url.hasSuffix(tokenA))
        let links = try decode([DeviceLink].self, #"[{"id": "inv_device2222222222", "created_at": "2026-12-08T16:40:00.000Z", "expires_at": "2026-12-09T16:40:00.000Z"}]"#)
        #expect(links.first?.expiresAt == t("2026-12-09T16:40:00.000Z"))
        let rec = try decode(CreatedRecoveryLink.self, """
        {"id": "inv_recover222222222", "url": "https://hub.example.org/join#t=\(tokenA)",
          "expires_at": "2026-12-09T16:40:00.000Z", "person": {"id": "per_bella33333333333", "name": "Bella"}}
        """)
        #expect(rec.person.name == "Bella")
        let device = try decode(TokenInfo.self, #"{"kind": "device", "name": "Alice", "account_name": "The Example Family"}"#)
        #expect(device.kind == .device && !device.coOwner && device.issuedBy == nil)
        let owner = try decode(TokenInfo.self, #"{"kind":"owner","name":"Anna","account_name":"Новаки","co_owner":true}"#)
        #expect(owner.kind == .owner && owner.coOwner)
        #expect(try decode(TokenInfo.self, #"{"kind":"future","name":"X"}"#).kind == .other("future"))
    }

    @Test func adminAccountsWithOwners() throws {
        let list = try decode([AdminAccount].self, """
        [{"id": "acc_carlos2222222222", "name": "The Carlos Family", "members": 3, "created_at": "2026-11-02T10:00:00.000Z",
          "owners": [{"id": "per_carlos2222222222", "name": "Carlos", "recovery": null}]},
         {"id": "acc_b", "name": "B", "members": [{}, {}], "modules": 2, "created_at": "2026-11-02T10:00:00.000Z"},
         {"id": "acc_c", "name": "C", "members": null, "created_at": "2026-11-02T10:00:00.000Z"}]
        """)
        #expect(list[0].members == 3 && list[0].owners?.first?.name == "Carlos" && list[0].owners?.first?.recovery == .allowed(nil))
        #expect(list[1].members == 2 && list[1].modules == 2 && list[1].owners == nil)
        #expect(list[2].members == 0 && list[2].modules == 0)
    }

    @Test func aMemberRowWithALiveRecoveryLink() throws {
        let m = try decode(Member.self, """
        {"id":"per_b","name":"Bella","role":"member","joined_at":"2026-11-01T10:00:00.000Z","you":false,
         "recovery":{"id":"inv_r","created_at":"2026-12-08T16:40:00.000Z","expires_at":"2026-12-09T16:40:00.000Z",
                     "created_by":{"id":"per_a","name":"Alice"}}}
        """)
        #expect(m.recovery.link?.createdBy.name == "Alice")
        #expect(m.recovery.isAllowed)
    }

    @Test func aRowsRecoveryKeyIsAbsentNullOrALink() throws {
        let head = #"{"id":"per_b","name":"Bella","role":"member","joined_at":"2026-11-01T10:00:00.000Z","you":false"#
        let absent = try decode(Member.self, head + "}")
        let null = try decode(Member.self, head + #","recovery":null}"#)
        let live = try decode(Member.self, head + """
        ,"recovery":{"id":"inv_r","created_at":"2026-12-08T16:40:00.000Z","expires_at":"2026-12-09T16:40:00.000Z",
                     "created_by":{"id":"per_a","name":"Alice"}}}
        """)
        #expect(absent.recovery == .notAllowed && !absent.recovery.isAllowed && absent.recovery.link == nil)
        #expect(null.recovery == .allowed(nil) && null.recovery.isAllowed && null.recovery.link == nil)
        #expect(live.recovery.isAllowed && live.recovery.link?.id == "inv_r")

        // The same three on an owner row of the superadmin's list.
        let owners = try decode([AdminOwner].self, """
        [{"id":"per_c","name":"Carlos"},
         {"id":"per_d","name":"Dana","recovery":null},
         {"id":"per_e","name":"Eve","recovery":{"id":"inv_r","created_at":"2026-12-08T16:40:00.000Z",
           "expires_at":"2026-12-09T16:40:00.000Z","created_by":{"id":"per_a","name":"Alice"}}}]
        """)
        #expect(owners.map(\.recovery.isAllowed) == [false, true, true])
        #expect(owners[2].recovery.link?.createdBy.name == "Alice")
    }

    @Test func aRowsRecoveryStateSurvivesAnEncodeAndDecode() throws {
        let link = RecoveryLinkInfo(id: "inv_r", createdAt: t("2026-12-08T16:40:00.000Z"),
                                    expiresAt: t("2026-12-09T16:40:00.000Z"),
                                    createdBy: PersonRef(id: "per_a", name: "Alice"))
        for state in [RecoveryState.notAllowed, .allowed(nil), .allowed(link)] {
            let member = Member(id: "per_b", name: "Bella", role: .member, joinedAt: t("2026-11-01T10:00:00.000Z"),
                                you: false, recovery: state)
            let data = try HubJSON.encoder().encode(member)
            let object = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
            #expect(object.keys.contains("recovery") == state.isAllowed, "the key is written only when allowed")
            #expect(try HubJSON.decoder().decode(Member.self, from: data) == member)
            let owner = AdminOwner(id: "per_c", name: "Carlos", recovery: state)
            #expect(try HubJSON.decoder().decode(AdminOwner.self,
                                                 from: try HubJSON.encoder().encode(owner)) == owner)
        }
    }

    @Test func passkeysWithTheAppName() throws {
        let list = try decode([Passkey].self, """
        [{"id":"pk_a","name":"Family Hub AI","created_at":"2026-12-08T16:40:00.000Z","last_used_at":null,"app":"Family Hub AI"},
         {"id":"pk_b","name":"iPhone","created_at":"2026-12-08T16:40:00.000Z","last_used_at":"2026-12-08T16:41:00.000Z"}]
        """)
        #expect(list[0].app == "Family Hub AI" && list[0].lastUsedAt == nil)
        #expect(list[1].app == nil && list[1].lastUsedAt != nil)
    }

    // MARK: The web mocks

    @Test func anAccountWithModulesAsTheMocksAnswerIt() throws {
        let a = try decode(Account.self, """
        {"id":"acc_family","name":"Наша семья",
         "members":[{"id":"per_alice","name":"Алиса","role":"owner","joined_at":"2026-10-29T12:00:00.000Z","you":true},
                    {"id":"per_bob","name":"Боб","role":"member","joined_at":"2026-10-30T12:00:00.000Z","you":false}],
         "invites":[{"id":"inv_grandma","name":"Бабушка","expires_at":"2026-12-09T08:00:00.000Z"}],
         "modules":[{"id":"school","name":"Школьный дневник","description":"…","enabled":true,"configured":true,"healthy":true,"mcp_url":"https://hub.example.org/mcp/school"},
                    {"id":"notes","name":"Блокнот","description":"…","enabled":true,"configured":false,"healthy":true,"mcp_url":"https://hub.example.org/mcp/notes",
                     "setup_scope":"person","setup_steps":[{"id":"login","note":{"ru":"Почта","en":"Email"}},{"id":"code"}],
                     "setup_errors":{"invalid_code":{"ru":"Код не подошёл.","en":"That code didn't work."}}}],
         "leaving":[{"id":"notes","name":"Блокнот","hidden":true}]}
        """)
        #expect(a.members.count == 2 && a.members[0].you)
        #expect(a.invites.first?.name == "Бабушка")
        #expect(a.modules[0].setupScope == .account && !a.modules[0].isPersonal)
        #expect(a.modules[1].isPersonal)
        #expect(a.modules[1].setupSteps.map(\.id) == ["login", "code"])
        #expect(a.modules[1].setupErrors["invalid_code"]?.text("en") == "That code didn't work.")
        #expect(a.leaving.first?.hidden == true)
        // Go's null lists.
        let bare = try decode(Account.self, #"{"id":"a","name":"F","members":null,"invites":null}"#)
        #expect(bare.members.isEmpty && bare.modules.isEmpty && bare.leaving.isEmpty)
    }

    @Test func aStepSetupStateWithASealingKey() throws {
        let s = try decode(SetupState.self, """
        {"fields":[{"key":"login","label":{"ru":"Почта","en":"Email"},"type":"text","required":true,"set":true,"step":"login"},
                   {"key":"code","label":{"ru":"Код из письма","en":"Code from the email"},"type":"text","required":true,"set":false,"step":"code"},
                   {"key":"password","label":"Password","type":"sealed","required":false,"set":false,"step":"code"}],
         "configured":false,"error":"invalid_code","step":"code",
         "key":{"kid":"test-only-key-1","alg":"RSA-OAEP-256","spki":"MIIB"},
         "note":{"ru":"Введите код","en":"Enter the code"},"error_text":{"ru":"Код не подошёл.","en":"That code didn't work."}}
        """)
        #expect(s.fields.map(\.type) == [.text, .text, .sealed])
        #expect(s.fields[2].label.text("de") == "Password")
        #expect(s.key?.kid == "test-only-key-1")
        #expect(s.note?.text("ru") == "Введите код")
        #expect(s.errorText?.text("pl") == "That code didn't work.")
        let simple = try decode(SetupState.self, #"{"fields":null,"configured":true}"#)
        #expect(simple.fields.isEmpty && simple.key == nil && simple.step == nil)
    }

    @Test func labelsPickTheWebsWay() {
        let l = LocalizedText(["ru": "Почта", "en": "Email", "de": "E-Mail"])
        #expect(l.text("de") == "E-Mail")
        #expect(l.text("uk") == "Email")
        #expect(LocalizedText(["ru": "Почта"]).text("uk") == "Почта")
        #expect(LocalizedText(["pl": "Poczta", "it": "Posta"]).text("en") == "Posta")
        #expect(LocalizedText(plain: "Login").text("ru") == "Login")
        #expect(LocalizedText([:]).text("en") == "")
    }

    @Test func connectionsInEveryForm() throws {
        let list = try decode([Connection].self, """
        [{"grant_id":"grt_alice_school","resource":"school","assistant":"chatgpt","client_name":"ChatGPT",
          "person":{"id":"per_alice","name":"Алиса"},"created_at":"2026-12-05T16:40:00.000Z","last_used_at":null},
         {"grant_id":"","id":"lk_1","resource":{"id":"photos","name":"Фотоальбом"},"assistant":"site","client_name":"Site",
          "label":"Old key","person":{"id":"per_bob","name":"Боб"}}]
        """)
        #expect(list[0].id == "grt_alice_school" && list[0].resource.id == "school")
        #expect(list[1].id == "lk_1" && list[1].resource.name == "Фотоальбом" && list[1].label == "Old key")
        #expect(list[1].createdAt == nil)
    }

    @Test func auditEntriesInEveryForm() throws {
        let list = try decode([AuditEntry].self, """
        [{"id":"a0000000000000000000000a","at":"2026-12-08T16:15:00.000Z","action":"auth.login","actor":"per_alice","actor_name":"Алиса","detail":null,"ip":"203.0.113.7"},
         {"id":"a00000000000000000000002","at":"2026-10-29T12:00:00.000Z","action":"admin.setup-link","actor":null,"detail":null},
         {"id":"a3","at":"2026-10-29T12:00:00.000Z","action":"oauth.grant.create","actor":{"id":"per_bob","name":"Боб"},"target":"school","detail":{"assistant":"claude"}}]
        """)
        #expect(list[0].actorID == "per_alice" && list[0].actorName == "Алиса" && list[0].detail.isEmpty)
        #expect(list[1].actorID == nil)
        #expect(list[2].actorID == "per_bob" && list[2].actorName == "Боб" && list[2].detail["assistant"] == "claude")
    }

    @Test func anAdminModuleIsNamedAsItsTab() throws {
        let mods = try decode([AdminModule].self, """
        [{"id":"browser","name":"Browser","version":"0.1.0","repo":"github.com/example/browser","path":"",
          "commit":"0123456789abcdef0123456789abcdef01234567","state":"running","deployed_at":"2026-12-05T16:40:00.000Z",
          "visibility":{"all":true,"accounts":[]},"enabled_in":1,"secrets":[],"title":{"en":"Browser","ru":"Браузер"}},
         {"id":"hello","name":"Hello","version":"0.1.0","repo":"github.com/example/hello","path":"",
          "commit":"0123456789abcdef0123456789abcdef01234567","state":"running","deployed_at":"2026-12-05T16:40:00.000Z",
          "visibility":{"all":true,"accounts":[]},"enabled_in":0}]
        """)
        #expect(mods[0].displayName("ru") == "Браузер")
        #expect(mods[0].displayName("ru-PL") == "Браузер")
        #expect(mods[0].displayName("pl") == "Browser")
        #expect(mods[1].title.isEmpty && mods[1].displayName("ru") == "Hello")
    }

    @Test func anAccountModuleIsNamedAsItsTab() {
        let tab = ModuleTab(title: ["en": "Browser", "ru": "Браузер"], icon: "globe")
        let browser = AccountModule(id: "browser", name: "Browser", description: "", enabled: true, configured: true,
                                    healthy: true, mcpURL: "", tab: tab)
        #expect(browser.displayName("ru") == "Браузер")
        #expect(browser.displayName("pl") == "Browser")
        var bare = browser
        bare.tab = nil
        bare.name = "Plain"
        #expect(bare.displayName("ru") == "Plain")
    }

    @Test func theDeployersAnswers() throws {
        let mods = try decode([AdminModule].self, """
        [{"id":"school","name":"Школьный дневник","version":"1.4.0","repo":"github.com/example/school-module","path":"app",
          "commit":"0123456789abcdef0123456789abcdef01234567","state":"running","deployed_at":"2026-12-05T16:40:00.000Z",
          "visibility":{"all":true,"accounts":[]},"enabled_in":2,"secrets":[]},
         {"id":"hello","name":"Заметки","version":"0.1.0","repo":"github.com/example/hello","path":"","tag":"v0.1.0",
          "commit":"0123456789abcdef0123456789abcdef01234567","state":"stopped","deployed_at":"2026-12-05T16:40:00.000Z",
          "visibility":{"all":false,"accounts":null},"enabled_in":["acc_a","acc_b","acc_c"]}]
        """)
        #expect(mods[0].enabledIn == 2 && mods[0].state == .running && mods[0].visibility.all)
        #expect(mods[1].enabledIn == 3 && mods[1].tag == "v0.1.0" && mods[1].visibility.accounts.isEmpty && mods[1].secrets.isEmpty)

        let job = try decode(Job.self, """
        {"id":"job_ab12cd34","module":"school","kind":"deploy","state":"failed",
         "steps":[{"name":"fetch","state":"succeeded"},{"name":"sandbox","state":"failed","detail":"tools/list does not match the manifest"}],
         "log_tail":"#1 [internal] load build definition from Dockerfile","started_at":"2026-12-08T16:40:00.123456789Z",
         "finished_at":"2026-12-08T16:40:04.4Z"}
        """)
        #expect(job.isDone && job.steps[1].state == .failed)
        #expect(abs(job.startedAt.timeIntervalSince(t("2026-12-08T16:40:00.000Z")) - 0.123456789) < 1e-6)
        #expect(job.finishedAt != nil)

        let rel = try decode(ModuleRelease.self, """
        {"module":"school","state":"update","update":true,"installed":{"commit":"c1","tag":"v1.4.0","version":"1.4.0"},
         "latest":{"commit":"c2","tag":"v1.5.0","version":"1.5.0","url":"https://github.com/example/school-module/releases/tag/v1.5.0"},
         "checked_at":"2026-12-08T16:40:00.000Z"}
        """)
        #expect(rel.state == .update && rel.latest?.tag == "v1.5.0")
        let none = try decode(ModuleRelease.self, #"{"module":"hello","state":"no_releases","update":true,"installed":{"commit":"c1"},"latest":{"commit":"c3","branch":"main"}}"#)
        #expect(none.state == .noReleases && none.latest?.branch == "main" && none.checkedAt == nil)

        let plan = try decode(PlanResponse.self, """
        {"allowed":true,"commit":"c4","tag":"v1.5.0",
         "manifest":{"contract":1,"id":"school","name":"Школьный дневник","description":"d","version":"1.5.0",
                     "http":{"port":8080,"health":"/healthz","mcp":"/mcp"},
                     "tools":[{"name":"grades","title":"Оценки","access":"read"}],
                     "processes":{"worker":{"command":["python","-m","worker"]}},
                     "storage":{"volume":true,"database":"mongo"},"egress":["portal.example.org"],
                     "setup":[{"key":"login","label":{"ru":"Логин дневника","en":"Diary login"},"type":"text","required":true}],
                     "secrets":["API_TOKEN"],"limits":{"memory":"512m","cpus":0.5}},
         "problems":[{"code":"egress.host","message":"egress api.example.com","fatal":false}]}
        """)
        #expect(plan.manifest.tools.first?.access == "read")
        #expect(plan.manifest.processes["worker"]?.command == ["python", "-m", "worker"])
        #expect(plan.manifest.setup.first?.required == true)
        #expect(plan.manifest.limits?.memory == "512m")
        #expect(plan.problems.first?.fatal == false)
        let refused = try decode(PlanResponse.self, """
        {"allowed":false,"commit":"","manifest":{"contract":0,"id":"","name":"","description":"","version":"","http":{"port":0,"health":"","mcp":""},"tools":null,"storage":{"volume":false}},
         "problems":[{"code":"allowlist","message":"not in the allowlist","fatal":true}]}
        """)
        #expect(!refused.allowed && refused.manifest.tools.isEmpty)

        #expect(try decode([KeptModule].self, #"[{"id":"weather","kept_in":2}]"#).first?.keptIn == 2)
        #expect(try decode(Allowlist.self, #"{"patterns":null}"#).patterns.isEmpty)
        let alerts = try decode([ModuleAlert].self, #"[{"module":"school","account":"acc_kowalscy","since":"2026-12-08T16:00:00.000Z"},{"module":"hello","since":"2026-12-08T16:00:00.000Z"}]"#)
        #expect(alerts[0].account == "acc_kowalscy" && alerts[1].account == nil)
        let tg = try decode(TelegramSettings.self, #"{"chat_id":"-1001234567890","token_set":true,"watched":["school"]}"#)
        #expect(tg.tokenSet && tg.watched == ["school"])
        #expect(try decode(ModuleStatus.self, #"{"configured":true,"healthy":false,"detail":"The portal does not answer (HTTP 503)."}"#).detail != nil)
    }

    @Test func requestBodiesEncodeAsTheHubReadsThem() throws {
        func json(_ v: some Encodable) throws -> String {
            String(decoding: try HubJSON.encoder().encode(v), as: UTF8.self)
        }
        #expect(try json(TelegramUpdate(watched: [])) == #"{"watched":[]}"#)
        #expect(try json(TelegramUpdate(chatID: "", token: "1:x")) == #"{"chat_id":"","token":"1:x"}"#)
        #expect(try json(DeployRequest(repo: "github.com/example/hello", commit: "c", tag: "v1.0.0"))
                == #"{"commit":"c","path":"","repo":"github.com/example/hello","tag":"v1.0.0"}"#)
        #expect(try json(Visibility(all: false, accounts: ["acc_a"])) == #"{"accounts":["acc_a"],"all":false}"#)
        #expect(try json(InviteRequest(name: "Bella")) == #"{"name":"Bella"}"#)
        #expect(try json(PlanRequest(repo: "r", ref: "main")) == #"{"path":"","ref":"main","repo":"r"}"#)
    }
}

@Suite("HubJSON times")
struct HubJSONTimeTests {
    @Test(arguments: [
        ("2026-12-08T16:40:00.000Z", 0.0),
        ("2026-12-08T16:40:00Z", 0.0),
        ("2026-12-08T16:40:00.5Z", 0.5),
        ("2026-12-08T16:40:00.123456789Z", 0.123456789),
        ("2026-12-08T17:40:00.000+01:00", 0.0),
        ("2026-12-08T13:40:00-03:00", 0.0),
        ("2026-12-08t16:40:00z", 0.0),
    ])
    func parses(s: String, fraction: Double) throws {
        let base = try #require(HubJSON.parseTime("2026-12-08T16:40:00Z"))
        let d = try #require(HubJSON.parseTime(s))
        #expect(abs(d.timeIntervalSince(base) - fraction) < 1e-6)
    }

    @Test(arguments: ["", "2026-12-08", "2026-12-08T16:40:00", "2026-12-08 16:40:00Z", "2026-13-08T16:40:00Z",
                      "2026-12-08T16:40:00.Z", "2026-12-08T16:40:00.000Zjunk", "0001-01-01T00:00:00+1:00"])
    func refuses(s: String) {
        #expect(HubJSON.parseTime(s) == nil)
    }

    @Test func formatsAsTheHub() throws {
        let d = try #require(HubJSON.parseTime("2026-12-08T16:40:00.123456Z"))
        #expect(HubJSON.formatTime(d) == "2026-12-08T16:40:00.123Z")
        #expect(HubJSON.formatTime(try #require(HubJSON.parseTime("0001-01-01T00:00:00Z"))) == "0001-01-01T00:00:00.000Z")
    }
}
