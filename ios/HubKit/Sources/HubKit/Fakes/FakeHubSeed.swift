import Foundation

// The in-memory state of FakeHub and its seed: a faithful port of the hub web's mocks (web/src/mocks/data.ts,
// icons.ts), made-up people and modules, plus the native additions of NATIVE.md (sessions, device and recovery links,
// the recovery notice) the web mocks do not have yet.

extension FakeHub {
    /// The web mocks' scenarios (`?mock=<name>`), with the same names.
    public enum Scenario: String, Sendable, CaseIterable {
        /// Alice: the owner of «Наша семья» and the superadmin; three families, three modules.
        case `default`
        /// Bob, a member of Alice's family.
        case member
        /// As `member`, and Alice has made a live recovery link for Bob: his `me` carries `pendingRecovery`.
        case pendingRecovery = "pending-recovery"
        /// Nobody signed in.
        case signedOut = "signed-out"
        /// A hub with no family yet (its first run is web-only).
        case notSetUp = "not-set-up"
        /// Only Alice, no modules.
        case fresh
        /// The school diary refuses the saved login, the photo album does not answer, hello failed, an alert is on.
        case trouble
        /// The first "delete everything" fails in the school diary.
        case deleteFails = "delete-fails"
        /// The family still holds the data of a module that is not installed.
        case deleteKept = "delete-kept"
        /// A personal service (the notebook) on for the family: Bob signed in to his, Alice not yet.
        case personal
        /// As `personal`, seen by Bob.
        case personalMember = "personal-member"
        /// The notebook switched off for the family, seen by Bob, who is still signed in to it.
        case personalOff = "personal-off"
        /// The notebook switched off, seen by Alice, who is signed in to it too.
        case personalOffOwner = "personal-off-owner"
        /// The notebook hidden from the family by the superadmin, while Alice and Bob are signed in to it.
        case personalHidden = "personal-hidden"
        /// Alice, whose only way in is the app's key: no browser passkey, one app session.
        case appKeyOnly = "app-key-only"
        /// Alice with live recovery links: one for Bob in her family, one for Marek (an owner, as the superadmin sees
        /// him).
        case recoveryLive = "recovery-live"
        /// The English family of the app's "Try the demo" (FakeHubDemo.swift): Alice, the owner and superadmin of Our
        /// Family, with reminders, a school diary, a photo album and a notebook.
        case demo
        /// "Delete my account" on the demo's English data, seen by Bella, a member: it is `allowed`.
        case leaveMember = "leave-member"
        /// As `leaveMember`, seen by Bob, an owner while Alice, another owner, remains: `allowed`.
        case leaveOwner = "leave-owner"
        /// As `leaveMember`, seen by Morgan, the only owner of the Hilltop Family: `last_owner`.
        case leaveLastOwner = "leave-last-owner"
        /// As `leaveMember`, seen by Alice, the hub's superadmin: `superadmin`.
        case leaveSuperadmin = "leave-superadmin"
        /// The allowlist also holds a repo whose plan comes back with fatal findings
        /// (`github.com/example/fatal-module`) and one whose plan fails with `502 upstream`
        /// (`github.com/example/unplannable-module`).
        case planProblems = "plan-problems"
    }

    struct MAccount: Sendable {
        var id: String
        var name: String
        var createdAt: Date
    }

    struct MPerson: Sendable {
        var id: String
        var account: String
        var name: String
        var role: Role
        var superadmin: Bool
        var joinedAt: Date
        var notice: RecoveryNotice?
    }

    struct MInvite: Sendable {
        var id: String
        var token: String
        var kind: InviteKind
        var account: String?
        var name: String
        var createdAt: Date
        var expiresAt: Date
        var used = false
        /// device: the person; recovery: the target.
        var personID: String?
        var createdBy: String?
    }

    struct MModule: Sendable {
        var id: String
        var repo: String
        var path: String
        var commit: String
        var prevCommit: String?
        var tag: String?
        var prevTag: String?
        var state: ModuleState
        var deployedAt: Date
        var visibility: Visibility
        var manifest: Manifest
    }

    struct MSwitch: Sendable {
        var account: String
        var module: String
        var enabled: Bool
        var set: [String: Bool]
        var healthy: Bool
        var error: String?
        /// Who of the family may use the module (the owner always may).
        var access = ModuleAccess.all
    }

    /// A person's «all in one» card as they saved it: the ids ticked in, and the ids the card held then (a service
    /// that is on the card now and not in `seen` is new).
    struct MBundleChoice: Sendable {
        var ticked: [String]
        var seen: [String]
    }

    struct MPersonal: Sendable {
        var account: String
        var person: String
        var module: String
        var set: [String: Bool]
        var step: String?
        var error: String?
        var configured: Bool
    }

    struct MGrant: Sendable {
        var grantID: String
        var account: String
        var person: String
        var module: String
        var assistant: String
        var clientName: String
        var createdAt: Date
        var lastUsedAt: Date?
    }

    struct MPasskey: Sendable {
        var id: String
        var person: String
        var name: String
        var createdAt: Date
        var lastUsedAt: Date?
        var app: String?
    }

    struct MSession: Sendable {
        var id: String
        var person: String
        var kind: SessionKind
        var client: String?
        var platform: String?
        var createdAt: Date
        var lastSeenAt: Date
        var expiresAt: Date
    }

    enum MEffect: Sendable {
        case deploy(repo: String, path: String, commit: String, tag: String?, manifest: Manifest)
        case state(ModuleState)
        case rollback
        case remove(wipe: Bool)
        case wipe
        /// The disk's clean job (FakeHubResources.swift).
        case clean
    }

    struct MJob: Sendable {
        var id: String
        var module: String
        var kind: String
        var steps: [String]
        var started: Date
        var fail: String?
        var applied = false
        var effect: MEffect
    }

    struct MAudit: Sendable {
        var id: String
        var at: Date
        var account: String?
        var actor: String?
        var action: String
        var target: String?
        var detail: [String: String]?
        var ip: String?
    }

    /// The mock hub's whole state.
    struct State: Sendable {
        var scenario: Scenario
        var viewer: String?
        var sessionID: String?
        var sessionToken: String?
        var lastPerson: String?
        var stepUpUntil: Date
        var accounts: [MAccount]
        var people: [MPerson]
        var invites: [MInvite]
        var modules: [MModule]
        var switches: [MSwitch]
        var personal: [MPersonal]
        var grants: [MGrant]
        var passkeys: [MPasskey]
        var sessions: [MSession]
        var jobs: [MJob]
        var audit: [MAudit]
        var allowlist: [String]
        var alerts: [ModuleAlert]
        var telegram: (chatID: String, token: String)
        var watched: [String]
        var failDeleteOnce: String?
        /// A registration between begin and finish.
        var pending: (token: String, name: String, accountName: String?)?
        var seq = 100
        /// Devices, switches, calls, pushes and tabs (FakeHubPush.swift).
        var push = PushState()
        /// Every access change that reached the hub, `module:mode:person,person` each (the owner's id is dropped).
        var accessChanges: [String] = []
        /// Each person's saved «all in one» card, by person id; a person who never saved has none.
        var bundleChoices: [String: MBundleChoice] = [:]
        /// Every write of the «all in one» card that was saved, the ticked ids joined by "," each.
        var bundleWrites: [String] = []
        /// Live sessions' viewers (FakeHubLive.swift).
        var live = LiveState()
        /// The tunnel card's tunnels, by scope (FakeHubTunnel.swift); a scope without one answers 404, as an older hub.
        var tunnels: [TunnelScope: FakeTunnel] = [:]
        /// The tunnel writes that reached the hub, oldest first.
        var tunnelWrites: [String] = []
        /// The codes the modules show at their setup steps: module → field key → code (FakeHubSetupCode.swift).
        var setupCodes: [String: [String: String]] = [:]
        /// How the linked-device sample finishes its waiting step; nil while it is not offered.
        var linking: SetupCodeLinking?
        /// The reads of its waiting step since it was reached.
        var linkReads = 0
        /// The reads of its waiting step the hub still answers before a 429 `rate_limited` (with this Retry-After), as
        /// the hub's 30 a minute; nil: no limit.
        var linkReadLimit: (left: Int, retryAfter: Int)?
        /// The reads of its waiting step answer 502 `upstream`.
        var linkReadsFail = false
        /// Every setup PUT that reached the hub, `module:key,key` each (the keys sorted, never the values).
        var setupPuts: [String] = []
        #if !os(watchOS)
        /// The «Ресурсы» page's sample (FakeHubResources.swift); nil: an older hub, every route answers 404.
        var resources: FakeResources?
        #endif
    }
}

/// The fixed data of the mocks.
enum FakeData {
    /// The mocks' commit of a seed: FNV-1a rounds, 40 hex characters (data.ts `commitOf`).
    static func commitOf(_ seed: String) -> String {
        var h: UInt32 = 0x811C_9DC5
        var out = ""
        var round: UInt32 = 0
        while out.count < 40 {
            for unit in seed.utf16 {
                h ^= UInt32(unit) &+ round
                h = h &* 0x0100_0193
            }
            out += String(format: "%08x", h)
            round += 1
        }
        return String(out.prefix(40))
    }

    static func label(_ ru: String, _ en: String) -> LocalizedText { LocalizedText(["ru": ru, "en": en]) }

    static let school = Manifest(
        id: "school", name: "Школьный дневник",
        description: "Школьный дневник: оценки, расписание и сообщения от учителей.", version: "1.4.0",
        tools: [
            ManifestTool(name: "grades", title: "Оценки", access: "read"),
            ManifestTool(name: "timetable", title: "Расписание", access: "read"),
            ManifestTool(name: "messages_list", title: "Сообщения от учителей", access: "read"),
            ManifestTool(name: "announcements", title: "Объявления школы", access: "read"),
            ManifestTool(name: "message_send", title: "Написать учителю", access: "write"),
            ManifestTool(name: "message_mark_read", title: "Отметить сообщение прочитанным", access: "write"),
        ],
        processes: ["worker": Manifest.Process(command: ["python", "-m", "worker"])],
        storage: Manifest.Storage(volume: true, database: "mongo"),
        egress: ["portal.example.org", "api.example.org"],
        setup: [
            ManifestSetupField(key: "login", label: label("Логин дневника", "Diary login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: label("Пароль дневника", "Diary password"), type: .secret,
                               required: true),
        ])

    static let photos = Manifest(
        id: "photos", name: "Фотоальбом", description: "Семейные альбомы и недавние снимки.", version: "0.9.2",
        tools: [
            ManifestTool(name: "albums", title: "Альбомы", access: "read"),
            ManifestTool(name: "recent", title: "Последние снимки", access: "read"),
            ManifestTool(name: "search", title: "Поиск по подписям", access: "read"),
            ManifestTool(name: "album_create", title: "Создать альбом", access: "write"),
        ],
        storage: Manifest.Storage(volume: true), egress: ["photos.example.org"],
        setup: [
            ManifestSetupField(key: "login", label: label("Логин фотосервиса", "Photo service login"), type: .text,
                               required: true),
            ManifestSetupField(key: "password", label: label("Пароль фотосервиса", "Photo service password"),
                               type: .secret, required: true),
        ])

    static let hello = Manifest(
        id: "hello", name: "Заметки", description: "Пример модуля: общие заметки семьи.", version: "0.1.0",
        tools: [
            ManifestTool(name: "note_list", title: "Список заметок", access: "read"),
            ManifestTool(name: "note_add", title: "Добавить заметку", access: "write"),
        ],
        storage: Manifest.Storage(volume: false))

    /// A personal setup in two steps: an email address, then the emailed code and a sealed password.
    static let notes = Manifest(
        id: "notes", name: "Блокнот", description: "Личные заметки: у каждого в семье свой блокнот.",
        version: "0.3.0",
        tools: [
            ManifestTool(name: "note_search", title: "Поиск по заметкам", access: "read"),
            ManifestTool(name: "note_add", title: "Добавить заметку", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"), egress: ["notes.example.org"],
        setup: [
            ManifestSetupField(key: "login", label: label("Почта", "Email"), type: .text, required: true, step: "login"),
            ManifestSetupField(key: "code", label: label("Код из письма", "Code from the email"), type: .text,
                               required: true, step: "code"),
            ManifestSetupField(key: "password", label: label("Пароль (если включён)", "Password (if you set one)"),
                               type: .sealed, step: "code"),
        ],
        setupScope: .person,
        setupSteps: [
            SetupStep(id: "login", note: label("Блокнот пришлёт на эту почту код для входа.",
                                               "The notebook emails a sign-in code to this address.")),
            SetupStep(id: "code", note: label("Введите код из письма. Если в Блокноте включён пароль, введите и его.",
                                              "Enter the code from the email, and your notebook password if you set one.")),
        ],
        setupErrors: [
            "invalid_code": label("Код не подошёл. Проверьте письмо и введите код ещё раз.",
                                  "That code didn't work. Check the email and enter it again."),
            "password_required": label("В Блокноте включён пароль: введите его вместе с кодом.",
                                       "Your notebook has a password: enter it with the code."),
        ],
        personDelete: true)

    /// The manifest the mock deployer finds at a repo's root.
    static let known: [String: Manifest] = [
        "github.com/example/school-module": school,
        "github.com/example/photos-module": photos,
        "github.com/example/hello": hello,
        "github.com/example/notes-module": notes,
    ]

    /// The repos' release tags, the highest first.
    static let releases: [String: [(tag: String, commit: String)]] = [
        "github.com/example/school-module": [
            ("v1.5.0", commitOf("school-1.5.0")), ("v1.4.0", commitOf("school-1.4.0")),
            ("v1.3.2", commitOf("school-1.3.2")),
        ],
        "github.com/example/photos-module": [("v0.9.2", commitOf("photos-0.9.2")), ("v0.9.1", commitOf("photos-0.9.1"))],
    ]

    /// What an unknown repo "contains": one read tool, one secret.
    static func genericManifest(_ repo: String) -> Manifest {
        let last = repo.split(separator: "/").last.map(String.init) ?? "module"
        var id = String(last.lowercased().map { ($0.isASCII && ($0.isLetter || $0.isNumber)) || $0 == "-" ? $0 : "-" })
        while let f = id.first, !(f.isASCII && f.isLetter) { id.removeFirst() }
        if id.isEmpty { id = "module" }
        return Manifest(id: String(id.prefix(31)), name: last.prefix(1).uppercased() + last.dropFirst(),
                        description: "Модуль из \(repo).", version: "0.1.0",
                        tools: [ManifestTool(name: "status", title: "Статус", access: "read")],
                        storage: Manifest.Storage(volume: true), egress: ["api.example.com"], secrets: ["API_TOKEN"])
    }

    /// The mock modules' icon.png (icons.ts): school and hello have one, photos does not.
    static let icons: [String: (hash: String, png: String)] = [
        "school": ("98f7e2d3ca0c09d2", "iVBORw0KGgoAAAANSUhEUgAAAIAAAACACAIAAABMXPacAAABo0lEQVR42uzcQU7EMAwFULBmx5FZc2TW5Qwjlfi7fn+NhONXJwWpeV3X9SF9KS0AAEAAABAAAAQAAAEAQAAAEAAABAAAAQBAAAAQAAAEAAABAEAAABAAAATA+LwG1fr188YP/37PWNRn+BcybzV9IkYuwC2tz2dIBLi99ckMWQD/2vpMhlrY/cO/awbA+Y6EGPRvQe2N6N2Oann322uo5d1vr6R0v7ce/wta+RaU9vg3VlW631tb6X5vhc6ATWdA/uN/vk4TsGYCpjz+h6s1ATsmYNbjf7JmE7DyL2EBsAlg4gFwrHITYAsCIAAACAAAAgCAAAAgAAAIAAB3ZcoXoy2VmwBbEAB5PsDEY+BMzSZgzRY0awiOVWsCNh3CU4bgZJ0mYNlraP4QHK6wHr/C8NpqyTpjq3IGLDsDYoegq55auOaoSmrtykNqSLkzruUbggT+WrsJhGyAtfMYzDl+3BsK4BSDm3PbGNwd3YDh9nSZ9hYEQAAAEAAABAAAAQBAAAAQAAAEAAABAEAAABAAAAQAAAEAQAAAEAAABMDc/AUAAP//UAlq1i+UCBEAAAAASUVORK5CYII="),
        "hello": ("7f4712f6c774af28", "iVBORw0KGgoAAAANSUhEUgAAAIAAAACACAIAAABMXPacAAAA5klEQVR42uzdwQmAMAyG0SA56ZJupkt6tkOUn1J43wKFPNJj2/9zltZ1GAEAAAIAQAAACAAAAQAgAAAEAIAAABAAAAIAQAAACAAAAQAgAAAEAIDm6/gJ97f3hN7LBriCBACAAAAQAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAAEAAAAgAAAEAIAAABACAAAAQAABKl/8/IPz+vg0QAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAIAAABACAagQAAP//HpEFWvuVlbgAAAAASUVORK5CYII="),
    ]

    /// The notebook's sealing key: the throwaway test key of `pkg/contract/sealed/testdata/test-key.json`.
    static let sealKey = SealKey(
        kid: "test-only-key-1", alg: "RSA-OAEP-256",
        spki: "MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAngPIqPWQ0ZYqDGPN7Y0owVoeU0nHIYpHqY5BSGukQdc85u/X81H9dlvN" +
            "S4950GujyJP/9ajqXp8G9Zi7EAoPppeSWhf6xI/704dsYn4BDMgCgBrLNK19Fymzx4SOuTJE2JGch1+ONn+j+Q89bULzxSR3ZeQ2" +
            "u2f+KMBDPcOra912O1W0BT6KXSdzTtOkFiKNN7hWmUPzP5mtAvhr2UPM6hl3qlkQ082rKU+e68oicBHrDNcG1S3axsBg1qdnDZRK" +
            "A/+ZYIgx11VNpHluoXgO5VjC1p3dpGtHhVzhezKPw526/QibZeyw7Nx7Bj4943WQZ84xNMnhLiWhtRYn+rirh9jQRC4zR5dx6cIm" +
            "ND03Vw0FKRefmORQ9LbPmAQGI4Ifs4Zks5HxdlDZvy7nNmot+Xv1VM/2siCdgIcJRg6+oc6dHsQpL5lQCCC4uAdDxU44YlkOs8Bv" +
            "CVyHkWAVCg6jAFRR9FGjtEE+7znmzZnyGsAkfJ80wOT+AJGONLCXAvatAgMBAAE=")

    static func seed(_ scenario: FakeHub.Scenario, now: Date) -> FakeHub.State {
        if scenario == .demo { return demoSeed(now: now) }
        if let viewer = scenario.leaveViewer { return leaveSeed(scenario, viewer: viewer, now: now) }
        let H: TimeInterval = 3600
        let D: TimeInterval = 24 * H
        func ago(_ s: TimeInterval) -> Date { now.addingTimeInterval(-s) }
        func ahead(_ s: TimeInterval) -> Date { now.addingTimeInterval(s) }
        let fam = "acc_family", friends = "acc_kowalscy", nowak = "acc_nowak"
        let app = "Family Hub AI"
        var s = FakeHub.State(
            scenario: scenario,
            viewer: "per_alice",
            sessionID: "ses_phone22222222222",
            sessionToken: nil,
            lastPerson: "per_alice",
            stepUpUntil: .distantPast,
            accounts: [
                .init(id: fam, name: "Наша семья", createdAt: ago(40 * D)),
                .init(id: friends, name: "Ковальские", createdAt: ago(12 * D)),
                .init(id: nowak, name: "Новаки", createdAt: ago(2 * H)),
            ],
            people: [
                .init(id: "per_alice", account: fam, name: "Алиса", role: .owner, superadmin: true, joinedAt: ago(40 * D)),
                .init(id: "per_bob", account: fam, name: "Боб", role: .member, superadmin: false, joinedAt: ago(39 * D)),
                .init(id: "per_marek", account: friends, name: "Марек", role: .owner, superadmin: false,
                      joinedAt: ago(12 * D)),
                .init(id: "per_ola", account: friends, name: "Оля", role: .member, superadmin: false, joinedAt: ago(11 * D)),
                .init(id: "per_kuba", account: friends, name: "Куба", role: .member, superadmin: false, joinedAt: ago(9 * D)),
            ],
            invites: [
                .init(id: "inv_grandma", token: "member-ok", kind: .member, account: fam, name: "Бабушка",
                      createdAt: ago(4 * H), expiresAt: ahead(20 * H)),
                .init(id: "inv_anna", token: "owner-ok", kind: .owner, account: nowak, name: "Анна",
                      createdAt: ago(2 * H), expiresAt: ahead(22 * H)),
            ],
            modules: [
                .init(id: "school", repo: "github.com/example/school-module", path: "app",
                      commit: commitOf("school-1.4.0"), prevCommit: commitOf("school-1.3.2"), state: .running,
                      deployedAt: ago(3 * D), visibility: Visibility(all: true), manifest: school),
                .init(id: "photos", repo: "github.com/example/photos-module", path: "", commit: commitOf("photos-0.9.2"),
                      state: .running, deployedAt: ago(6 * D), visibility: Visibility(all: false, accounts: [fam]),
                      manifest: photos),
                .init(id: "hello", repo: "github.com/example/hello", path: "", commit: commitOf("hello-0.1.0"),
                      state: .stopped, deployedAt: ago(9 * D), visibility: Visibility(all: false), manifest: hello),
            ],
            switches: [
                .init(account: fam, module: "school", enabled: true, set: ["login": true, "password": true], healthy: true),
                .init(account: fam, module: "photos", enabled: true, set: ["login": true, "password": true], healthy: true,
                      access: .selected(["per_bob"])),
                .init(account: friends, module: "school", enabled: true, set: ["login": true, "password": true],
                      healthy: true),
                // "weather" is not deployed any more but its data was kept.
                .init(account: friends, module: "weather", enabled: true, set: [:], healthy: false),
                .init(account: nowak, module: "weather", enabled: true, set: [:], healthy: false),
            ],
            personal: [],
            grants: [
                .init(grantID: "grt_alice_school", account: fam, person: "per_alice", module: "school",
                      assistant: "chatgpt", clientName: "ChatGPT", createdAt: ago(3 * D), lastUsedAt: ago(25 * 60)),
                .init(grantID: "grt_bob_school", account: fam, person: "per_bob", module: "school", assistant: "claude",
                      clientName: "Claude", createdAt: ago(2 * D), lastUsedAt: ago(5 * H)),
                .init(grantID: "grt_alice_photos", account: fam, person: "per_alice", module: "photos",
                      assistant: "claude", clientName: "Claude", createdAt: ago(6 * D), lastUsedAt: ago(26 * H)),
            ],
            passkeys: [
                .init(id: "pk_iphone", person: "per_alice", name: "iPhone", createdAt: ago(40 * D),
                      lastUsedAt: ago(20 * 60)),
                .init(id: "pk_mac", person: "per_alice", name: "MacBook Pro", createdAt: ago(38 * D), lastUsedAt: ago(2 * D)),
                .init(id: "pk_app", person: "per_alice", name: app, createdAt: ago(1 * D), lastUsedAt: ago(10 * 60),
                      app: app),
                .init(id: "pk_bob", person: "per_bob", name: "iPhone", createdAt: ago(39 * D), lastUsedAt: ago(5 * H)),
            ],
            sessions: [
                .init(id: "ses_phone22222222222", person: "per_alice", kind: .app, client: app, platform: "iPhone",
                      createdAt: ago(1 * D), lastSeenAt: ago(60), expiresAt: ahead(6 * D)),
                .init(id: "ses_laptop2222222222", person: "per_alice", kind: .browser, client: "Chrome", platform: "Mac",
                      createdAt: ago(2 * D), lastSeenAt: ago(8 * H), expiresAt: ahead(5 * D)),
                .init(id: "ses_bobphone22222222", person: "per_bob", kind: .browser, client: "Safari", platform: "iPhone",
                      createdAt: ago(3 * D), lastSeenAt: ago(5 * H), expiresAt: ahead(4 * D)),
            ],
            jobs: [],
            audit: [
                .init(id: "a0000000000000000000000a", at: ago(25 * 60), account: fam, actor: "per_alice",
                      action: "auth.login", ip: "203.0.113.7"),
                .init(id: "a00000000000000000000009", at: ago(5 * H), account: fam, actor: "per_bob",
                      action: "oauth.grant.create", target: "school", detail: ["assistant": "claude"], ip: "203.0.113.9"),
                .init(id: "a00000000000000000000008", at: ago(26 * H), account: fam, actor: "per_alice",
                      action: "module.setup", target: "photos"),
                .init(id: "a00000000000000000000007", at: ago(3 * D), actor: "per_alice", action: "module.deploy",
                      target: "school", detail: ["commit": String(commitOf("school-1.4.0").prefix(12))]),
                .init(id: "a00000000000000000000006", at: ago(6 * D), actor: "per_alice", action: "module.deploy",
                      target: "photos"),
                .init(id: "a00000000000000000000005", at: ago(12 * D), actor: "per_alice", action: "account.create",
                      target: friends),
                .init(id: "a00000000000000000000004", at: ago(39 * D), account: fam, actor: "per_bob", action: "auth.join"),
                .init(id: "a00000000000000000000003", at: ago(40 * D), account: fam, actor: "per_alice",
                      action: "auth.register"),
                .init(id: "a00000000000000000000002", at: ago(40 * D), action: "admin.setup-link"),
            ],
            allowlist: [
                "github.com/example/school-module@main,stable",
                "github.com/example/photos-module@main,stable",
                "github.com/example/hello@main",
                "github.com/example/weather-mcp@main",
                "github.com/example/broken-module@main",
            ],
            alerts: [],
            telegram: ("", ""),
            watched: [])

        switch scenario {
        case .default, .demo, .deleteFails, .deleteKept, .leaveMember, .leaveOwner, .leaveLastOwner, .leaveSuperadmin:
            if scenario == .deleteFails { s.failDeleteOnce = "school" }
            if scenario == .deleteKept {
                s.switches.append(.init(account: fam, module: "weather", enabled: true, set: [:], healthy: false))
            }
        case .member, .pendingRecovery:
            s.viewer = "per_bob"
            s.sessionID = "ses_bobphone22222222"
            if scenario == .pendingRecovery {
                s.invites.append(.init(id: "inv_recover_bob", token: "recover-bob", kind: .recovery, account: fam,
                                       name: "Боб", createdAt: ago(10 * 60), expiresAt: ahead(23 * H),
                                       personID: "per_bob", createdBy: "per_alice"))
            }
        case .appKeyOnly:
            s.passkeys = s.passkeys.filter { $0.person != "per_alice" || $0.app != nil }
            s.sessions = s.sessions.filter { $0.person != "per_alice" || $0.kind == .app }
        case .recoveryLive:
            s.invites.append(.init(id: "inv_recover_bob", token: "recover-bob", kind: .recovery, account: fam,
                                   name: "Боб", createdAt: ago(10 * 60), expiresAt: ahead(23 * H),
                                   personID: "per_bob", createdBy: "per_alice"))
            s.invites.append(.init(id: "inv_recover_marek", token: "recover-marek", kind: .recovery, account: friends,
                                   name: "Марек", createdAt: ago(30 * 60), expiresAt: ahead(23 * H),
                                   personID: "per_marek", createdBy: "per_alice"))
        case .planProblems:
            s.allowlist.append("github.com/example/fatal-module@main")
            s.allowlist.append("github.com/example/unplannable-module@main")
        case .signedOut:
            s.viewer = nil
            s.sessionID = nil
        case .notSetUp:
            s.viewer = nil
            s.sessionID = nil
            s.accounts = []
            s.people = []
            s.passkeys = []
            s.grants = []
            s.switches = []
            s.sessions = []
            s.audit = s.audit.filter { $0.action == "admin.setup-link" }
            s.invites = [.init(id: "inv_setup", token: "setup-ok", kind: .setup, name: "", createdAt: now,
                               expiresAt: ahead(15 * 60))]
            s.modules = s.modules.filter { $0.id != "hello" }.map { var m = $0; m.visibility = Visibility(all: true); return m }
        case .fresh:
            s.accounts = s.accounts.filter { $0.id == fam }
            s.people = s.people.filter { $0.id == "per_alice" }
            s.passkeys = s.passkeys.filter { $0.person == "per_alice" }
            s.sessions = s.sessions.filter { $0.person == "per_alice" }
            s.invites = []
            s.modules = []
            s.switches = []
            s.grants = []
            s.audit = s.audit.filter { $0.action.hasPrefix("auth.") || $0.action.hasPrefix("admin.") }
        case .trouble:
            s.switches = s.switches.map { x in
                guard x.account == fam else { return x }
                var y = x
                if x.module == "school" {
                    y.set = [:]
                    y.healthy = false
                    y.error = "invalid_credentials"
                } else {
                    y.healthy = false
                }
                return y
            }
            s.modules = s.modules.map { var m = $0; if m.id == "hello" { m.state = .failed }; return m }
            s.alerts = [ModuleAlert(module: "school", account: friends, since: ago(40 * 60))]
            s.telegram = ("-1001234567890", "set")
            s.watched = ["school"]
        case .personal, .personalMember, .personalOff, .personalOffOwner, .personalHidden:
            var notes = MModuleSeed.notes(deployedAt: ago(D))
            var on = FakeHub.MSwitch(account: fam, module: "notes", enabled: true, set: [:], healthy: true)
            s.allowlist.append("github.com/example/notes-module@main")
            s.personal = [.init(account: fam, person: "per_bob", module: "notes", set: ["login": true], configured: true)]
            if scenario == .personalMember || scenario == .personalOff {
                s.viewer = "per_bob"
                s.sessionID = "ses_bobphone22222222"
            }
            if scenario == .personalOff || scenario == .personalOffOwner { on.enabled = false }
            if scenario == .personalHidden { notes.visibility = Visibility(all: false) }
            if scenario == .personalOffOwner || scenario == .personalHidden {
                s.personal.append(.init(account: fam, person: "per_alice", module: "notes", set: ["login": true],
                                        configured: true))
            }
            s.modules.append(notes)
            s.switches.append(on)
        }
        s.lastPerson = s.viewer ?? "per_alice"
        s.push = .seed(scenario, now: now)
        return s
    }
}

/// The notebook's module row.
enum MModuleSeed {
    static func notes(deployedAt: Date) -> FakeHub.MModule {
        FakeHub.MModule(id: "notes", repo: "github.com/example/notes-module", path: "",
                        commit: FakeData.commitOf("notes-0.3.0"), state: .running, deployedAt: deployedAt,
                        visibility: Visibility(all: false, accounts: ["acc_family"]), manifest: FakeData.notes)
    }
}
