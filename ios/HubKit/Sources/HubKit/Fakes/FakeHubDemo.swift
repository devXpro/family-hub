import Foundation

// FakeHub's demo scenario (`Scenario.demo`): the English family the app's "Try the demo" runs on, and the module
// catalogue behind it. Everything is made up: neutral names (Alice, Sam, Bella, Riley, Dana), `example.com` addresses,
// times relative to the hub's clock so the lists stay believable whenever the demo is opened.
//
// The catalogue (`FakeCatalog`) is what FakeHub looks up per module: manifests of the repositories, release tags, tabs,
// notify kinds, the document's own actions, forms and the module's words. The mock scenarios use `FakeCatalog.mock`
// (the web mocks' Russian and English samples, unchanged); `demo` uses `FakeCatalog.demo` (English only).
//
// Not real: the same as FakeHub, and the demo is not a second implementation: it is the same hub with other data.

/// What FakeHub knows about modules, per scenario.
struct FakeCatalog: Sendable {
    /// The words a fake module answers a tab action with.
    struct Words: Sendable {
        var gone: String
        var marked: String
        var deleted: String
        var unavailable: String
    }

    /// Repo → the manifest its root holds.
    var known: [String: Manifest]
    /// Repo → release tags, the highest first.
    var releases: [String: [(tag: String, commit: String)]]
    /// Module → its tab.
    var tabs: [String: ModuleTab]
    /// Module → the kinds its manifest declares in `notify`.
    var notify: [String: [NotifyKind]]
    /// Module → the document's own actions.
    var docActions: [String: [TabAction]]
    /// Module → form → the form as the hub answers it.
    var forms: [String: [String: ModuleForm]]
    var tabEmpty: TabEmpty
    var words: Words
    /// The manifest of a repo the catalogue does not know.
    var generic: @Sendable (String) -> Manifest
    /// A module's tab as it starts, at the hub's time.
    var tabSections: @Sendable (String, Date) -> [TabSection]

    /// The web mocks' samples.
    static let mock = FakeCatalog(
        known: FakeData.known, releases: FakeData.releases, tabs: FakeData.tabs, notify: FakeData.notify,
        docActions: FakeData.docActions, forms: FakeData.forms, tabEmpty: FakeData.tabEmpty,
        words: Words(gone: "Этого уже нет: обновите вкладку.", marked: "Отмечено прочитанным", deleted: "Удалено",
                     unavailable: "Это действие в демо недоступно."),
        generic: { FakeData.genericManifest($0) }, tabSections: { id, _ in FakeData.tabSections(id) })
}

extension FakeHub {
    /// The catalogue of this hub's scenario.
    var catalog: FakeCatalog { db.scenario.usesDemoData ? .demo : .mock }

    /// The demo hub's address.
    public static let demoOrigin = HubOrigin("https://hub.example.com")!

    /// The demo's viewer: the id, the name and the family's name of the saved hub the app makes for it.
    public static let demoViewer = (id: "per_alice", name: "Alice", family: "Our Family")
}

extension FakeData {
    private static func en(_ text: String) -> LocalizedText { LocalizedText(["en": text]) }

    // MARK: Modules

    static let demoReminders = Manifest(
        id: "reminders", name: "Reminders",
        description: "Family reminders that can ring your phone: one list for everyone, one tap to mark a task done.",
        version: "2.2.0",
        tools: [
            ManifestTool(name: "reminders_list", title: "List reminders", access: "read"),
            ManifestTool(name: "reminder_create", title: "Add a reminder", access: "write"),
            ManifestTool(name: "reminder_done", title: "Mark a reminder done", access: "write"),
            ManifestTool(name: "reminder_snooze", title: "Snooze a reminder", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"))

    static let demoSchool = Manifest(
        id: "school", name: "School Diary",
        description: "Grades, the timetable and messages from teachers, read from the school's portal.",
        version: "1.4.0",
        tools: [
            ManifestTool(name: "grades", title: "Grades", access: "read"),
            ManifestTool(name: "timetable", title: "Timetable", access: "read"),
            ManifestTool(name: "messages_list", title: "Messages from teachers", access: "read"),
            ManifestTool(name: "message_send", title: "Write to a teacher", access: "write"),
            ManifestTool(name: "message_mark_read", title: "Mark a message read", access: "write"),
        ],
        processes: ["worker": Manifest.Process(command: ["python", "-m", "worker"])],
        storage: Manifest.Storage(volume: true, database: "mongo"), egress: ["portal.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Diary login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: en("Diary password"), type: .secret, required: true),
        ])

    static let demoPhotos = Manifest(
        id: "photos", name: "Photo Album", description: "Family albums and the latest photos.", version: "0.9.2",
        tools: [
            ManifestTool(name: "albums", title: "Albums", access: "read"),
            ManifestTool(name: "recent", title: "Latest photos", access: "read"),
            ManifestTool(name: "album_create", title: "Create an album", access: "write"),
        ],
        storage: Manifest.Storage(volume: true), egress: ["photos.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Photo service login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: en("Photo service password"), type: .secret, required: true),
        ])

    /// A personal setup in two steps: an email address, then the emailed code and a sealed password.
    static let demoNotes = Manifest(
        id: "notes", name: "Notebook", description: "Private notes: everyone in the family has a notebook of their own.",
        version: "0.3.0",
        tools: [
            ManifestTool(name: "note_search", title: "Search notes", access: "read"),
            ManifestTool(name: "note_add", title: "Add a note", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"), egress: ["notes.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Email"), type: .text, required: true, step: "login"),
            ManifestSetupField(key: "code", label: en("Code from the email"), type: .text, required: true, step: "code"),
            ManifestSetupField(key: "password", label: en("Password"), type: .sealed, required: true, step: "code"),
        ],
        setupScope: .person,
        setupSteps: [
            SetupStep(id: "login", note: en("The notebook emails a sign-in code to this address. In the demo, no email is sent.")),
            SetupStep(id: "code", note: en("Type any code and any password: this is a demo, nothing is checked.")),
        ],
        setupErrors: [
            "invalid_code": en("That code didn't work. Type another one."),
            "password_required": en("Type a password with the code."),
        ],
        personDelete: true)

    static let demoRecipes = Manifest(
        id: "recipes", name: "Recipes", description: "Meal ideas and shopping lists from the family's favourite recipes.",
        version: "0.4.1",
        tools: [
            ManifestTool(name: "recipes_search", title: "Search recipes", access: "read"),
            ManifestTool(name: "shopping_list", title: "Shopping list", access: "read"),
            ManifestTool(name: "shopping_add", title: "Add to the shopping list", access: "write"),
        ],
        storage: Manifest.Storage(volume: true))

    static let demoWeather = Manifest(
        id: "weather", name: "Weather", description: "The forecast for the family's city, with a short morning summary.",
        version: "1.0.3",
        tools: [
            ManifestTool(name: "forecast", title: "Forecast for the next days", access: "read"),
            ManifestTool(name: "today", title: "Today's weather", access: "read"),
        ],
        storage: Manifest.Storage(volume: false), egress: ["api.example.com"])

    static let demoPets = Manifest(
        id: "pets", name: "Pets", description: "Vet visits, vaccinations and feeding times for the family's pets.",
        version: "0.2.0",
        tools: [
            ManifestTool(name: "pets_list", title: "List pets", access: "read"),
            ManifestTool(name: "visit_add", title: "Add a vet visit", access: "write"),
        ],
        storage: Manifest.Storage(volume: true, database: "mongo"))

    static let demoKnown: [String: Manifest] = [
        "github.com/example/reminders-module": demoReminders,
        "github.com/example/school-diary-module": demoSchool,
        "github.com/example/photo-album-module": demoPhotos,
        "github.com/example/notebook-module": demoNotes,
        "github.com/example/recipes-module": demoRecipes,
        "github.com/example/weather-module": demoWeather,
        "github.com/example/pets-module": demoPets,
    ]

    static let demoReleases: [String: [(tag: String, commit: String)]] = [
        "github.com/example/reminders-module": [("v2.2.0", commitOf("reminders-2.2.0")), ("v2.1.0", commitOf("reminders-2.1.0"))],
        "github.com/example/school-diary-module": [
            ("v1.5.0", commitOf("school-1.5.0")), ("v1.4.0", commitOf("school-1.4.0")), ("v1.3.2", commitOf("school-1.3.2")),
        ],
        "github.com/example/photo-album-module": [("v0.9.2", commitOf("photos-0.9.2")), ("v0.9.1", commitOf("photos-0.9.1"))],
        "github.com/example/weather-module": [("v1.0.3", commitOf("weather-1.0.3")), ("v1.0.2", commitOf("weather-1.0.2"))],
    ]

    /// What an unknown repo "contains" in the demo: one read tool, one secret.
    static func demoGenericManifest(_ repo: String) -> Manifest {
        var manifest = genericManifest(repo)
        manifest.description = "A module from \(repo)."
        manifest.tools = [ManifestTool(name: "status", title: "Status", access: "read")]
        return manifest
    }

    // MARK: Tabs

    static let demoTabs: [String: ModuleTab] = [
        "reminders": ModuleTab(title: ["en": "Reminders"], icon: "bell"),
        "school": ModuleTab(title: ["en": "Diary"], icon: "school"),
    ]

    /// The reminders tab is the tasks sample (`FakeHub.demoTasks`); the diary's rows are these.
    static func demoTabSections(_ module: String) -> [TabSection] {
        let delete = TabAction(id: "delete", title: "Delete", style: .destructive, confirm: "Delete this message?")
        guard module == "school" else { return [] }
        return [
            TabSection(id: "today", title: "Today", rows: [
                TabRow(id: "l1", title: "Maths", subtitle: "Room 12", detail: "8:00", emoji: "📐"),
                TabRow(id: "l2", title: "Physics", subtitle: "Instead of History", detail: "8:55", emoji: "🔭",
                       badge: TabBadge(text: "Changed", tone: .warning)),
                TabRow(id: "l3", title: "English", subtitle: "Room 4", detail: "9:50", emoji: "🇬🇧"),
            ]),
            TabSection(id: "grades", title: "New grades", footer: "Grades from the last week.", rows: [
                TabRow(id: "g1", title: "Maths", subtitle: "Unit test", badge: TabBadge(text: "5", tone: .success)),
                TabRow(id: "g2", title: "Physics", subtitle: "Lab report", badge: TabBadge(text: "3", tone: .danger)),
                TabRow(id: "g3", title: "History", subtitle: "Oral answer", badge: TabBadge(text: "4", tone: .accent)),
            ]),
            TabSection(id: "messages", title: "Messages", rows: [
                TabRow(id: "m1", title: "Parent meeting", subtitle: "Class teacher", detail: "yesterday", emoji: "✉️",
                       badge: TabBadge(text: "New", tone: .accent),
                       actions: [TabAction(id: "read", title: "Mark as read"), delete]),
                TabRow(id: "m2", title: "Museum trip", subtitle: "Open in the diary", detail: "Mon", emoji: "🏛️",
                       url: "https://school.example.com/messages/42", actions: [delete]),
            ]),
        ]
    }

    static let demoNotify: [String: [NotifyKind]] = [
        "reminders": [.alert, .call],
        "school": [.alert],
        "photos": [.alert],
    ]

    static let demoTabEmpty = TabEmpty(title: "All caught up", text: "Nothing new right now.")
}

extension FakeCatalog {
    /// The demo family's modules, in English.
    static let demo = FakeCatalog(
        known: FakeData.demoKnown, releases: FakeData.demoReleases, tabs: FakeData.demoTabs, notify: FakeData.demoNotify,
        docActions: FakeData.docActions, forms: FakeData.forms, tabEmpty: FakeData.demoTabEmpty,
        words: Words(gone: "This is gone: reload the tab.", marked: "Marked as read", deleted: "Deleted",
                     unavailable: "This action is not in the demo."),
        generic: { FakeData.demoGenericManifest($0) }, tabSections: { id, _ in FakeData.demoTabSections(id) })
}

// MARK: The seed

extension FakeData {
    /// The demo family's tasks, at `now`: the clock times are today's, the later ones a few days on.
    static func demoTasks(now: Date) -> [FakeHub.MTask] {
        let calendar = Calendar.current
        let stamp = DateFormatter()
        stamp.locale = Locale(identifier: "en_US_POSIX")
        stamp.timeZone = calendar.timeZone
        stamp.dateFormat = "yyyy-MM-dd'T'HH:mm:ssxxxxx"
        let label = DateFormatter()
        label.locale = Locale(identifier: "en_US_POSIX")
        label.timeZone = calendar.timeZone
        label.dateFormat = "EEE, d MMM"
        func at(day: Int, _ hour: Int, _ minute: Int) -> Date {
            let start = calendar.startOfDay(for: calendar.date(byAdding: .day, value: day, to: now) ?? now)
            return calendar.date(bySettingHour: hour, minute: minute, second: 0, of: start) ?? start
        }
        func task(_ id: String, _ emoji: String, _ title: String, text: String = "", day: Int = 0, _ hour: Int,
                  _ minute: Int, people: [String], alert: String, repeats: String = "none", snoozed: Bool = false,
                  page: Bool = true) -> FakeHub.MTask {
            let date = at(day: day, hour, minute)
            return FakeHub.MTask(id: id, emoji: emoji, title: title, text: text, when: stamp.string(from: date),
                                 day: day == 0 ? nil : label.string(from: date), people: people, alert: alert,
                                 repeatRule: repeats, snoozed: snoozed, page: page)
        }
        return [
            task("t1", "👧", "Check Bella's homework",
                 text: "See whether Bella finished her maths homework and packed her bag for tomorrow. If not, sit down together for 20 minutes.",
                 18, 30, people: ["alice", "bella"], alert: "call"),
            task("t2", "🗑️", "Take out the trash", 19, 0, people: ["alice"], alert: "none", repeats: "weekly",
                 snoozed: true),
            task("t3", "🪴", "Water the plants", 20, 30, people: [], alert: "none", page: false),
            task("t4", "🎟️", "Book the tickets for the school trip",
                 text: "Two adults and one child. The sale ends on Friday.", day: 3, 19, 0, people: ["sam", "dana"],
                 alert: "call"),
            task("t5", "🎂", "Order the cake for Riley's party", text: "Chocolate, for twelve guests.", day: 8, 10, 0,
                 people: ["alice", "sam", "bella", "dana"], alert: "none"),
        ]
    }

    /// The demo hub's state: Alice, the owner of Our Family and the superadmin, at `now`.
    static func demoSeed(now: Date) -> FakeHub.State {
        let H: TimeInterval = 3600
        let D: TimeInterval = 24 * H
        func ago(_ s: TimeInterval) -> Date { now.addingTimeInterval(-s) }
        func ahead(_ s: TimeInterval) -> Date { now.addingTimeInterval(s) }
        let fam = "acc_family", hill = "acc_hilltop", river = "acc_riverside"
        let app = "Family Hub AI"
        var s = FakeHub.State(
            scenario: .demo,
            viewer: "per_alice",
            sessionID: "ses_phone22222222222",
            sessionToken: nil,
            lastPerson: "per_alice",
            stepUpUntil: .distantPast,
            accounts: [
                .init(id: fam, name: "Our Family", createdAt: ago(40 * D)),
                .init(id: hill, name: "Hilltop Family", createdAt: ago(12 * D)),
                .init(id: river, name: "Riverside Family", createdAt: ago(2 * H)),
            ],
            people: [
                .init(id: "per_alice", account: fam, name: "Alice", role: .owner, superadmin: true, joinedAt: ago(40 * D)),
                .init(id: "per_sam", account: fam, name: "Sam", role: .owner, superadmin: false, joinedAt: ago(39 * D)),
                .init(id: "per_bella", account: fam, name: "Bella", role: .member, superadmin: false, joinedAt: ago(38 * D)),
                .init(id: "per_riley", account: fam, name: "Riley", role: .member, superadmin: false, joinedAt: ago(30 * D)),
                .init(id: "per_dana", account: fam, name: "Dana", role: .member, superadmin: false, joinedAt: ago(21 * D)),
                .init(id: "per_morgan", account: hill, name: "Morgan", role: .owner, superadmin: false, joinedAt: ago(12 * D)),
                .init(id: "per_jules", account: hill, name: "Jules", role: .member, superadmin: false, joinedAt: ago(11 * D)),
            ],
            invites: [
                .init(id: "inv_jordan", token: "member-ok", kind: .member, account: fam, name: "Jordan",
                      createdAt: ago(4 * H), expiresAt: ahead(20 * H)),
                .init(id: "inv_taylor", token: "owner-ok", kind: .owner, account: river, name: "Taylor",
                      createdAt: ago(2 * H), expiresAt: ahead(22 * H)),
            ],
            modules: [
                .init(id: "reminders", repo: "github.com/example/reminders-module", path: "",
                      commit: commitOf("reminders-2.2.0"), prevCommit: commitOf("reminders-2.1.0"), tag: "v2.2.0",
                      prevTag: "v2.1.0", state: .running, deployedAt: ago(2 * D), visibility: Visibility(all: true),
                      manifest: demoReminders),
                .init(id: "school", repo: "github.com/example/school-diary-module", path: "",
                      commit: commitOf("school-1.4.0"), prevCommit: commitOf("school-1.3.2"), tag: "v1.4.0",
                      prevTag: "v1.3.2", state: .running, deployedAt: ago(5 * D), visibility: Visibility(all: true),
                      manifest: demoSchool),
                .init(id: "photos", repo: "github.com/example/photo-album-module", path: "",
                      commit: commitOf("photos-0.9.2"), tag: "v0.9.2", state: .running, deployedAt: ago(8 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoPhotos),
                .init(id: "notes", repo: "github.com/example/notebook-module", path: "", commit: commitOf("notes-0.3.0"),
                      state: .running, deployedAt: ago(10 * D), visibility: Visibility(all: false, accounts: [fam]),
                      manifest: demoNotes),
                .init(id: "recipes", repo: "github.com/example/recipes-module", path: "",
                      commit: commitOf("recipes-0.4.1"), state: .stopped, deployedAt: ago(15 * D),
                      visibility: Visibility(all: false), manifest: demoRecipes),
            ],
            switches: [
                .init(account: fam, module: "reminders", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "school", enabled: true, set: ["login": true, "password": true], healthy: true),
                .init(account: fam, module: "photos", enabled: true, set: ["login": true, "password": true], healthy: true,
                      access: .selected(["per_sam"])),
                .init(account: fam, module: "notes", enabled: true, set: [:], healthy: true),
                .init(account: hill, module: "reminders", enabled: true, set: [:], healthy: true),
                .init(account: hill, module: "school", enabled: true, set: ["login": true, "password": true], healthy: true),
            ],
            personal: [.init(account: fam, person: "per_sam", module: "notes", set: ["login": true], configured: true)],
            grants: [
                .init(grantID: "grt_alice_reminders", account: fam, person: "per_alice", module: "reminders",
                      assistant: "claude", clientName: "Claude", createdAt: ago(3 * D), lastUsedAt: ago(25 * 60)),
                .init(grantID: "grt_alice_school", account: fam, person: "per_alice", module: "school",
                      assistant: "chatgpt", clientName: "ChatGPT", createdAt: ago(6 * D), lastUsedAt: ago(26 * H)),
                .init(grantID: "grt_sam_reminders", account: fam, person: "per_sam", module: "reminders",
                      assistant: "chatgpt", clientName: "ChatGPT", createdAt: ago(2 * D), lastUsedAt: ago(5 * H)),
            ],
            passkeys: [
                .init(id: "pk_iphone", person: "per_alice", name: "iPhone", createdAt: ago(40 * D),
                      lastUsedAt: ago(20 * 60)),
                .init(id: "pk_mac", person: "per_alice", name: "MacBook", createdAt: ago(38 * D), lastUsedAt: ago(2 * D)),
                .init(id: "pk_app", person: "per_alice", name: app, createdAt: ago(1 * D), lastUsedAt: ago(10 * 60),
                      app: app),
                .init(id: "pk_sam", person: "per_sam", name: "iPhone", createdAt: ago(39 * D), lastUsedAt: ago(5 * H)),
            ],
            sessions: [
                .init(id: "ses_phone22222222222", person: "per_alice", kind: .app, client: app, platform: "iPhone",
                      createdAt: ago(1 * D), lastSeenAt: ago(60), expiresAt: ahead(6 * D)),
                .init(id: "ses_laptop2222222222", person: "per_alice", kind: .browser, client: "Safari", platform: "Mac",
                      createdAt: ago(2 * D), lastSeenAt: ago(8 * H), expiresAt: ahead(5 * D)),
                .init(id: "ses_samphone22222222", person: "per_sam", kind: .browser, client: "Safari", platform: "iPhone",
                      createdAt: ago(3 * D), lastSeenAt: ago(5 * H), expiresAt: ahead(4 * D)),
            ],
            jobs: [],
            audit: [
                .init(id: "a0000000000000000000000a", at: ago(25 * 60), account: fam, actor: "per_alice",
                      action: "auth.login", ip: "203.0.113.7"),
                .init(id: "a00000000000000000000009", at: ago(5 * H), account: fam, actor: "per_sam",
                      action: "oauth.grant.create", target: "reminders", detail: ["assistant": "chatgpt"],
                      ip: "203.0.113.9"),
                .init(id: "a00000000000000000000008", at: ago(26 * H), account: fam, actor: "per_alice",
                      action: "module.setup", target: "school"),
                .init(id: "a00000000000000000000007", at: ago(2 * D), actor: "per_alice", action: "module.deploy",
                      target: "reminders", detail: ["commit": String(commitOf("reminders-2.2.0").prefix(12))]),
                .init(id: "a00000000000000000000006", at: ago(5 * D), actor: "per_alice", action: "module.deploy",
                      target: "school"),
                .init(id: "a00000000000000000000005", at: ago(12 * D), actor: "per_alice", action: "account.create",
                      target: hill),
                .init(id: "a00000000000000000000004", at: ago(39 * D), account: fam, actor: "per_sam", action: "auth.join"),
                .init(id: "a00000000000000000000003", at: ago(40 * D), account: fam, actor: "per_alice",
                      action: "auth.register"),
                .init(id: "a00000000000000000000002", at: ago(40 * D), action: "admin.setup-link"),
            ],
            allowlist: [
                "github.com/example/reminders-module@main,stable",
                "github.com/example/school-diary-module@main,stable",
                "github.com/example/photo-album-module@main,stable",
                "github.com/example/notebook-module@main",
                "github.com/example/recipes-module@main",
                "github.com/example/weather-module@main,stable",
                "github.com/example/pets-module@main",
            ],
            alerts: [],
            telegram: ("", ""),
            watched: [])
        s.push = .seed(.demo, now: now)
        s.push.tasks = demoTasks(now: now)
        s.push.tasksModule = "reminders"
        return s
    }
}

extension FakeHub {
    /// The family of the tasks sample, the viewer first: id, name, whether it is the viewer.
    var taskPeople: [(id: String, name: String, me: Bool)] {
        db.scenario.usesDemoData
            ? [("alice", "You", true), ("sam", "Sam", false), ("bella", "Bella", false), ("riley", "Riley", false),
               ("dana", "Dana", false)]
            : Self.samplePeople
    }
}

extension FakeHub.Scenario {
    /// The scenario runs on the demo's English data.
    var usesDemoData: Bool { self == .demo || leaveViewer != nil }

    /// The viewer of a "delete my account" scenario (the demo's people), nil for any other scenario.
    var leaveViewer: String? {
        switch self {
        case .leaveMember: "per_bella"
        case .leaveOwner: "per_sam"
        case .leaveLastOwner: "per_morgan"
        case .leaveSuperadmin: "per_alice"
        default: nil
        }
    }
}

extension FakeData {
    /// The demo's English data seen by `viewer`, with the real rules of self-deletion (the demo itself always offers
    /// it): the viewer takes over the app session.
    static func leaveSeed(_ scenario: FakeHub.Scenario, viewer: String, now: Date) -> FakeHub.State {
        var s = demoSeed(now: now)
        s.scenario = scenario
        s.viewer = viewer
        s.lastPerson = viewer
        if let i = s.sessions.firstIndex(where: { $0.id == s.sessionID }) { s.sessions[i].person = viewer }
        return s
    }
}
