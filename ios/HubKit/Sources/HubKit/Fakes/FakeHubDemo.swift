import Foundation
import Synchronization

// FakeHub's demo scenario (`Scenario.demo`): the English family the app's "Try the demo" runs on, and the module
// catalogue behind it. Everything is made up: neutral names (Alice, Sam, Bella, Riley, Dana), `example.com` addresses,
// times relative to the hub's clock so the lists stay believable whenever the demo is opened.
//
// The catalogue (`FakeCatalog`) is what FakeHub looks up per module: manifests of the repositories, release tags, tabs,
// notify kinds, the document's own actions, forms and the module's words. The mock scenarios use `FakeCatalog.mock`
// (the web mocks' Russian and English samples, unchanged); `demo` uses `FakeCatalog.demo` (English).
//
// The demo's words are written in English and go through `FakeData.tr`, so the app can show them in its own language
// (`FakeHub.demoTranslate`, `FakeHub.demoLocale`); left unset, they stay the English written here.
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
        /// The toast of a "Done" action (the demo's shopping list).
        var done: String = "Done"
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
    /// The modules whose tab is pinned to the bar at first; nil: every module with a tab.
    var pinnedByDefault: Set<String>? = nil
    /// The manifest of a repo the catalogue does not know.
    var generic: @Sendable (String) -> Manifest
    /// A module's tab as it starts, at the hub's time.
    var tabSections: @Sendable (String, Date) -> [TabSection]
    /// The page of a row of a module's tab (module, section, row, the hub's time); nil: the row has none.
    var tabPage: @Sendable (String, String, String, Date) -> TabPage? = { _, _, _, _ in nil }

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
    public static let demoViewer = (id: "per_alice", name: "Alice", family: FakeData.tr("Our Family"))

    /// The demo's words in the app's language: an English text of the demo in (the key of the app's `DemoContent`
    /// table), its translation out. Unset, every word stays English, as the tests read them. The app sets it, with
    /// `demoLocale`, before it makes the demo's hub: the demo's fixed data (manifests, tabs, words) is built once, on
    /// first use, and the app's language never changes while it runs.
    public static var demoTranslate: @Sendable (String) -> String {
        get { demoLanguage.withLock { $0.translate } }
        set { demoLanguage.withLock { $0.translate = newValue } }
    }

    /// The language of the dates the demo writes into its rows (weekdays, months). Unset, `en_US_POSIX`.
    public static var demoLocale: Locale {
        get { demoLanguage.withLock { $0.locale } }
        set { demoLanguage.withLock { $0.locale = newValue } }
    }

    private static let demoLanguage = Mutex<(translate: @Sendable (String) -> String, locale: Locale)>(
        ({ $0 }, Locale(identifier: "en_US_POSIX")))

    /// `FakeData.tr`, for the hub's own answers.
    nonisolated func tr(_ english: String) -> String { FakeData.tr(english) }
}

extension FakeData {
    /// One of the demo's words in the app's language (`FakeHub.demoTranslate`): the English text in, its translation
    /// out.
    static func tr(_ english: String) -> String { FakeHub.demoTranslate(english) }

    /// `tr` of an English text with one `%@`, filled with `argument` (a date or a time).
    static func tr(_ english: String, _ argument: String) -> String { String(format: tr(english), argument) }

    /// A formatter of the dates the demo writes into its rows, in `FakeHub.demoLocale`: an English locale keeps
    /// `pattern` as it is, so the English rows stay as they were; another language writes the same fields its own
    /// way, in a module's style: the weekday (which leads a phrase) capitalised, the month with no dot ("Сб, 19 дек").
    static func demoDateFormatter(_ pattern: String, locale: Locale = FakeHub.demoLocale) -> DateFormatter {
        let f = DateFormatter()
        f.locale = locale
        f.timeZone = Calendar.current.timeZone
        if locale.language.languageCode == .english {
            f.dateFormat = pattern
        } else {
            f.setLocalizedDateFormatFromTemplate(pattern.filter(\.isLetter))
            let capital = { (s: String) in s.prefix(1).uppercased() + s.dropFirst() }
            let undotted = { (s: String) in s.replacingOccurrences(of: ".", with: "") }
            f.shortWeekdaySymbols = f.shortWeekdaySymbols.map(capital)
            f.shortStandaloneWeekdaySymbols = f.shortStandaloneWeekdaySymbols.map(capital)
            f.shortMonthSymbols = f.shortMonthSymbols.map(undotted)
            f.shortStandaloneMonthSymbols = f.shortStandaloneMonthSymbols.map(undotted)
        }
        return f
    }

    private static func en(_ text: String) -> LocalizedText { LocalizedText(["en": tr(text)]) }

    // MARK: Modules

    static let demoReminders = Manifest(
        id: "reminders", name: tr("Reminders"),
        description: tr("Family reminders that can ring your phone: one list for everyone, one tap to mark a task done."),
        version: "2.2.0",
        tools: [
            ManifestTool(name: "reminders_list", title: "List reminders", access: "read"),
            ManifestTool(name: "reminder_create", title: "Add a reminder", access: "write"),
            ManifestTool(name: "reminder_done", title: "Mark a reminder done", access: "write"),
            ManifestTool(name: "reminder_snooze", title: "Snooze a reminder", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"))

    static let demoSchool = Manifest(
        id: "school", name: tr("School Diary"),
        description: tr("Grades, the timetable and messages from teachers, read from the school's portal."),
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
        id: "photos", name: tr("Photo Album"), description: tr("Family albums and the latest photos."), version: "0.9.2",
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
        id: "notes", name: tr("Notebook"),
        description: tr("Private notes: everyone in the family has a notebook of their own."),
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

    /// Known to the catalogue and allowlisted but not deployed: the module an AI wrote from the parents' portal of a
    /// child's school (the gallery's "build it in one prompt" screen).
    static let demoSchoolPortal = Manifest(
        id: "school-portal", name: tr("School Portal"),
        description: tr("Grades, homework and messages to teachers, from the parents' portal of your child's school."),
        version: "1.0.0",
        tools: [
            ManifestTool(name: "grades", title: "Grades", access: "read"),
            ManifestTool(name: "homework", title: "Homework", access: "read"),
            ManifestTool(name: "timetable", title: "Timetable", access: "read"),
            ManifestTool(name: "messages_list", title: "Messages from teachers", access: "read"),
            ManifestTool(name: "message_send", title: "Write to a teacher", access: "write"),
            ManifestTool(name: "message_reply", title: "Reply to a teacher", access: "write"),
        ],
        processes: ["sync": Manifest.Process(command: ["node", "sync.js"])],
        storage: Manifest.Storage(volume: true), egress: ["portal.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Portal login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: en("Portal password"), type: .secret, required: true),
        ])

    /// Known to the catalogue and allowlisted but not deployed: what "Add a module" can install in the demo.
    static let demoRecipes = Manifest(
        id: "recipes", name: tr("Recipes"),
        description: tr("Meal ideas and weekly menus from the family's favourite recipes."),
        version: "0.4.1",
        tools: [
            ManifestTool(name: "recipes_search", title: "Search recipes", access: "read"),
            ManifestTool(name: "recipe_save", title: "Save a recipe", access: "write"),
        ],
        storage: Manifest.Storage(volume: true))

    static let demoWeather = Manifest(
        id: "weather", name: tr("Weather"),
        description: tr("The forecast for the family's city, with a short morning summary."),
        version: "1.0.3",
        tools: [
            ManifestTool(name: "forecast", title: "Forecast for the next days", access: "read"),
            ManifestTool(name: "today", title: "Today's weather", access: "read"),
        ],
        storage: Manifest.Storage(volume: false), egress: ["api.example.com"])

    static let demoPets = Manifest(
        id: "pets", name: tr("Pets"), description: tr("Vet visits, vaccinations and feeding times for the family's pets."),
        version: "0.2.0",
        tools: [
            ManifestTool(name: "pets_list", title: "List pets", access: "read"),
            ManifestTool(name: "visit_add", title: "Add a vet visit", access: "write"),
        ],
        storage: Manifest.Storage(volume: true, database: "mongo"))

    static let demoBank = Manifest(
        id: "bank", name: tr("Bank"),
        description: tr("The family card's balance and the latest payments, read from the bank."),
        version: "1.2.0",
        tools: [
            ManifestTool(name: "balance", title: "Card balance", access: "read"),
            ManifestTool(name: "payments", title: "Latest payments", access: "read"),
        ],
        storage: Manifest.Storage(volume: false), egress: ["api.bank.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Bank login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: en("Bank password"), type: .secret, required: true),
        ])

    static let demoChats = Manifest(
        id: "chats", name: tr("Chats"),
        description: tr("New messages from family and group chats, and replies you approve."),
        version: "0.7.0",
        tools: [
            ManifestTool(name: "chats_unread", title: "Unread chats", access: "read"),
            ManifestTool(name: "messages_read", title: "Read a chat", access: "read"),
            ManifestTool(name: "message_send", title: "Send a message", access: "write"),
        ],
        storage: Manifest.Storage(volume: true), egress: ["chat.example.com"])

    static let demoKindergarten = Manifest(
        id: "kindergarten", name: tr("Kindergarten"),
        description: tr("The menu, notes from the teacher, fees and absences, read from the kindergarten's portal."),
        version: "1.1.0",
        tools: [
            ManifestTool(name: "menu", title: "Today's menu", access: "read"),
            ManifestTool(name: "messages", title: "Notes from the teacher", access: "read"),
            ManifestTool(name: "payments", title: "Fees", access: "read"),
            ManifestTool(name: "absence_report", title: "Report an absence", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"), egress: ["portal.kindergarten.example.com"],
        setup: [
            ManifestSetupField(key: "login", label: en("Portal login"), type: .text, required: true),
            ManifestSetupField(key: "password", label: en("Portal password"), type: .secret, required: true),
        ])

    static let demoCar = Manifest(
        id: "car", name: tr("Car"), description: tr("Insurance, services and parking for the family car."),
        version: "0.5.0",
        tools: [
            ManifestTool(name: "car_status", title: "Insurance, service and parking", access: "read"),
            ManifestTool(name: "parking_extend", title: "Extend the parking", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"), egress: ["parking.example.com"])

    static let demoShopping = Manifest(
        id: "shopping", name: tr("Shopping list"),
        description: tr("One shopping list for the whole family: add, tick off, done."),
        version: "1.0.0",
        tools: [
            ManifestTool(name: "list_items", title: "The shopping list", access: "read"),
            ManifestTool(name: "item_add", title: "Add an item", access: "write"),
            ManifestTool(name: "item_done", title: "Mark an item done", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"))

    static let demoPasswords = Manifest(
        id: "passwords", name: tr("Passwords"),
        description: tr("The family's logins, kept on the hub: assistants sign in to websites without ever seeing them."),
        version: "1.0.0",
        tools: [
            ManifestTool(name: "logins_list", title: "The saved logins", access: "read"),
            ManifestTool(name: "login_use", title: "Sign in to a website", access: "write"),
        ],
        storage: Manifest.Storage(volume: false, database: "mongo"))

    static let demoKnown: [String: Manifest] = [
        "github.com/example/reminders-module": demoReminders,
        "github.com/example/school-diary-module": demoSchool,
        "github.com/example/photo-album-module": demoPhotos,
        "github.com/example/notebook-module": demoNotes,
        "github.com/example/recipes-module": demoRecipes,
        "github.com/example/school-portal-module": demoSchoolPortal,
        "github.com/example/weather-module": demoWeather,
        "github.com/example/pets-module": demoPets,
        "github.com/example/bank-module": demoBank,
        "github.com/example/chats-module": demoChats,
        "github.com/example/kindergarten-module": demoKindergarten,
        "github.com/example/car-module": demoCar,
        "github.com/example/shopping-list-module": demoShopping,
        "github.com/example/passwords-module": demoPasswords,
    ]

    static let demoReleases: [String: [(tag: String, commit: String)]] = [
        "github.com/example/reminders-module": [("v2.2.0", commitOf("reminders-2.2.0")), ("v2.1.0", commitOf("reminders-2.1.0"))],
        "github.com/example/school-diary-module": [
            ("v1.5.0", commitOf("school-1.5.0")), ("v1.4.0", commitOf("school-1.4.0")), ("v1.3.2", commitOf("school-1.3.2")),
        ],
        "github.com/example/photo-album-module": [("v0.9.2", commitOf("photos-0.9.2")), ("v0.9.1", commitOf("photos-0.9.1"))],
        "github.com/example/weather-module": [("v1.0.3", commitOf("weather-1.0.3")), ("v1.0.2", commitOf("weather-1.0.2"))],
        "github.com/example/bank-module": [("v1.2.0", commitOf("bank-1.2.0")), ("v1.1.0", commitOf("bank-1.1.0"))],
        "github.com/example/chats-module": [("v0.7.0", commitOf("chats-0.7.0")), ("v0.6.0", commitOf("chats-0.6.0"))],
        "github.com/example/kindergarten-module": [
            ("v1.1.0", commitOf("kindergarten-1.1.0")), ("v1.0.0", commitOf("kindergarten-1.0.0")),
        ],
        "github.com/example/car-module": [("v0.5.0", commitOf("car-0.5.0")), ("v0.4.0", commitOf("car-0.4.0"))],
        "github.com/example/pets-module": [("v0.2.0", commitOf("pets-0.2.0")), ("v0.1.0", commitOf("pets-0.1.0"))],
        "github.com/example/shopping-list-module": [("v1.0.0", commitOf("shopping-1.0.0"))],
        "github.com/example/passwords-module": [("v1.0.0", commitOf("passwords-1.0.0"))],
    ]

    /// What an unknown repo "contains" in the demo: one read tool, one secret.
    static func demoGenericManifest(_ repo: String) -> Manifest {
        var manifest = genericManifest(repo)
        manifest.description = "A module from \(repo)."
        manifest.tools = [ManifestTool(name: "status", title: "Status", access: "read")]
        return manifest
    }

    // MARK: Tabs

    /// Every service with a tab. Only Reminders and the diary are pinned to the bar (`FakeCatalog.pinnedByDefault`); the
    /// others open from the Services tab.
    static let demoTabs: [String: ModuleTab] = [
        "reminders": ModuleTab(title: ["en": tr("Reminders")], icon: "bell"),
        "school": ModuleTab(title: ["en": tr("Diary")], icon: "school"),
        "bank": ModuleTab(title: ["en": tr("Bank")], icon: "wallet"),
        "chats": ModuleTab(title: ["en": tr("Chats")], icon: "message"),
        "kindergarten": ModuleTab(title: ["en": tr("Kindergarten")], icon: "fork"),
        "car": ModuleTab(title: ["en": tr("Car")], icon: "car"),
        "pets": ModuleTab(title: ["en": tr("Pets")], icon: "pawprint"),
        "weather": ModuleTab(title: ["en": tr("Weather")], icon: "bolt"),
        "shopping": ModuleTab(title: ["en": tr("Shopping list")], icon: "cart"),
        "passwords": ModuleTab(title: ["en": tr("Passwords")], icon: "key"),
    ]

    static let demoPinned: Set<String> = ["reminders", "school"]

    /// The reminders tab is the tasks sample (`FakeHub.demoTasks`); the other tabs' rows are these, at `now` where a
    /// row names a day or a clock time.
    static func demoTabSections(_ module: String, now: Date) -> [TabSection] {
        let delete = TabAction(id: "delete", title: tr("Delete"), style: .destructive, confirm: tr("Delete this message?"))
        let read = TabAction(id: "read", title: tr("Mark as read"))
        let calendar = Calendar.current
        func format(_ pattern: String, _ date: Date) -> String { demoDateFormatter(pattern).string(from: date) }
        func day(_ offset: Int) -> Date { calendar.date(byAdding: .day, value: offset, to: now) ?? now }
        /// "Thu 10:30": the weekday `offset` days on, at a clock time.
        func visit(_ offset: Int, _ hour: Int, _ minute: Int) -> String {
            let d = calendar.date(bySettingHour: hour, minute: minute, second: 0, of: day(offset)) ?? now
            return format("EEE HH:mm", d)
        }
        switch module {
        case "school":
            return [
                TabSection(id: "today", title: tr("Today"), rows: [
                    TabRow(id: "l1", title: tr("Maths"), subtitle: tr("Room 12"), detail: "8:00", emoji: "📐"),
                    TabRow(id: "l2", title: tr("Physics"), subtitle: tr("Instead of History"), detail: "8:55", emoji: "🔭",
                           badge: TabBadge(text: tr("Changed"), tone: .warning)),
                    TabRow(id: "l3", title: tr("English"), subtitle: tr("Room 4"), detail: "9:50", emoji: "🇬🇧"),
                ]),
                TabSection(id: "grades", title: tr("New grades"), footer: tr("Grades from the last week."), rows: [
                    TabRow(id: "g1", title: tr("Maths"), subtitle: tr("Unit test"), badge: TabBadge(text: tr("5"), tone: .success)),
                    TabRow(id: "g2", title: tr("Physics"), subtitle: tr("Lab report"),
                           badge: TabBadge(text: tr("3"), tone: .danger)),
                    TabRow(id: "g3", title: tr("History"), subtitle: tr("Oral answer"),
                           badge: TabBadge(text: tr("4"), tone: .accent)),
                ]),
                TabSection(id: "messages", title: tr("Messages"), rows: [
                    TabRow(id: "m1", title: tr("Parent meeting"), subtitle: tr("Class teacher"), detail: tr("yesterday"),
                           emoji: "✉️", badge: TabBadge(text: tr("New"), tone: .accent), actions: [read, delete]),
                    TabRow(id: "m2", title: tr("Museum trip"), subtitle: tr("Open in the diary"), detail: tr("Mon"),
                           emoji: "🏛️", url: "https://school.example.com/messages/42", actions: [delete]),
                ]),
            ]
        case "bank":
            return [
                TabSection(id: "balance", title: tr("Family card"), rows: [
                    TabRow(id: "b1", title: tr("$1,284.50"), subtitle: tr("Available balance"), emoji: "💳"),
                ]),
                TabSection(id: "payments", title: tr("Latest payments"), rows: [
                    TabRow(id: "p1", title: tr("Green Market"), subtitle: tr("Groceries"), detail: tr("-$62.18"),
                           emoji: "🛒"),
                    TabRow(id: "p2", title: tr("Starlight Cinema"), subtitle: tr("Two tickets"), detail: tr("-$24.00"),
                           emoji: "🎬"),
                    TabRow(id: "p3", title: tr("School lunches"), subtitle: tr("December"), detail: tr("-$48.00"),
                           emoji: "🍎"),
                    TabRow(id: "p4", title: tr("Salary"), subtitle: tr("Incoming transfer"), detail: tr("+$3,200.00"),
                           emoji: "💼", badge: TabBadge(text: tr("Received"), tone: .success)),
                ]),
            ]
        case "chats":
            let new = TabBadge(text: tr("New"), tone: .accent)
            return [
                TabSection(id: "new", title: tr("New messages"), rows: [
                    TabRow(id: "c1", title: tr("Grandma"), subtitle: tr("Cake on Saturday?"),
                           detail: tr("12 min"), emoji: "👵", badge: new, actions: [read]),
                    TabRow(id: "c2", title: tr("Class 3B parents"), subtitle: tr("Sports kit Thursday"),
                           detail: tr("1 h"), emoji: "🎒", badge: new, actions: [read]),
                    TabRow(id: "c3", title: "Sam", subtitle: tr("Need anything?"),
                           detail: tr("2 h"), emoji: "🧔", badge: new, actions: [read]),
                    TabRow(id: "c4", title: "Dana", subtitle: tr("Trip photos!"), detail: tr("Yesterday"),
                           emoji: "📸", badge: new, actions: [read]),
                ]),
            ]
        case "kindergarten":
            return [
                TabSection(id: "menu", title: tr("Today's menu"), rows: [
                    TabRow(id: "k1", title: tr("Breakfast"), subtitle: tr("Oatmeal with apple and cinnamon"),
                           detail: "8:30", emoji: "🥣"),
                    TabRow(id: "k2", title: tr("Lunch"), subtitle: tr("Chicken soup and rice"),
                           detail: "11:45", emoji: "🍲"),
                    TabRow(id: "k3", title: tr("Snack"), subtitle: tr("Banana and yoghurt"), detail: "14:15", emoji: "🍌"),
                ]),
                TabSection(id: "teacher", title: tr("From the teacher"), rows: [
                    TabRow(id: "n1", title: tr("Rain boots tomorrow"), subtitle: tr("Park after lunch"),
                           detail: tr("Ms. Green"), emoji: "📝", badge: TabBadge(text: tr("New"), tone: .accent),
                           actions: [read]),
                ]),
                TabSection(id: "absences", title: tr("Absences"), rows: [
                    TabRow(id: "a1", title: "Riley", subtitle: tr("Sick day, reported by Alice"),
                           detail: format("EEE", day(-1)), emoji: "🤒",
                           badge: TabBadge(text: tr("Reported"), tone: .success)),
                ]),
            ]
        case "car":
            let until = now.addingTimeInterval(2 * 3600 + 15 * 60)
            return [
                TabSection(id: "soon", title: tr("Coming up"), rows: [
                    TabRow(id: "v1", title: tr("Insurance renews in 12 days"),
                           subtitle: tr("Policy ends %@", format("d MMM", day(12))),
                           detail: tr("12 days"), emoji: "🛡️", badge: TabBadge(text: tr("Soon"), tone: .warning)),
                    TabRow(id: "v2", title: tr("Next service"), subtitle: tr("Oil change and inspection"),
                           detail: format("d MMM", day(34)), emoji: "🔧"),
                ]),
                TabSection(id: "parking", title: tr("Parking"), rows: [
                    TabRow(id: "v3", title: tr("Paid until %@", format("HH:mm", until)),
                           subtitle: tr("Main Street garage, level 2"),
                           detail: tr("in 2 h"), emoji: "🅿️", badge: TabBadge(text: tr("Active"), tone: .success)),
                ]),
            ]
        case "pets":
            return [
                TabSection(id: "max", title: tr("Max, dog"), rows: [
                    TabRow(id: "x1", title: tr("Vet visit"), subtitle: tr("Dr. Brown's clinic"), detail: visit(3, 10, 30),
                           emoji: "🩺"),
                    TabRow(id: "x2", title: tr("Rabies vaccination due"), subtitle: tr("Due in 9 days"), emoji: "💉",
                           badge: TabBadge(text: tr("Due soon"), tone: .warning)),
                    TabRow(id: "x3", title: tr("Feeding"), subtitle: tr("Morning and evening"), detail: "7:30 / 18:00",
                           emoji: "🍖"),
                ]),
                TabSection(id: "luna", title: tr("Luna, cat"), rows: [
                    TabRow(id: "x4", title: tr("Flea treatment"), subtitle: tr("Last given 3 weeks ago"), emoji: "🐾"),
                    TabRow(id: "x5", title: tr("Feeding"), subtitle: tr("Morning and evening"), detail: "7:00 / 17:30",
                           emoji: "🐟"),
                ]),
            ]
        case "weather":
            func forecast(_ id: String, _ offset: Int, _ emoji: String, _ sky: String, _ range: String) -> TabRow {
                TabRow(id: id, title: format("EEEE", day(offset)), subtitle: tr(sky), detail: range, emoji: emoji)
            }
            return [
                TabSection(id: "today", title: tr("Today"), rows: [
                    TabRow(id: "w1", title: tr("Partly cloudy"), subtitle: tr("Feels like 3°, light wind"), detail: "5°",
                           emoji: "⛅"),
                ]),
                TabSection(id: "days", title: tr("Next days"), rows: [
                    forecast("w2", 1, "🌧️", "Light rain", "4° / 8°"),
                    forecast("w3", 2, "☁️", "Cloudy", "3° / 7°"),
                    forecast("w4", 3, "☀️", "Sunny", "1° / 6°"),
                    forecast("w5", 4, "🌨️", "Light snow", "-1° / 3°"),
                ]),
            ]
        case "shopping":
            let done = TabAction(id: "done", title: tr("Done"))
            return [
                TabSection(id: "list", title: tr("To buy"), footer: tr("Swipe a row to mark it done."), rows: [
                    TabRow(id: "s1", title: tr("Milk"), subtitle: tr("2 litres, added by Sam"), emoji: "🥛", actions: [done]),
                    TabRow(id: "s2", title: tr("Bread"), subtitle: tr("Whole grain"), emoji: "🍞", actions: [done]),
                    TabRow(id: "s3", title: tr("Apples"), subtitle: tr("1 kg"), emoji: "🍎", actions: [done]),
                    TabRow(id: "s4", title: tr("Dishwasher tablets"), subtitle: tr("Added by Alice"), emoji: "🧼",
                           actions: [done]),
                    TabRow(id: "s5", title: tr("Candles for Riley's party"), subtitle: tr("Pack of 12"), emoji: "🕯️",
                           actions: [done]),
                ]),
            ]
        case "passwords":
            return demoPasswordSections()
        default:
            return []
        }
    }

    static let demoNotify: [String: [NotifyKind]] = [
        "reminders": [.alert, .call],
        "school": [.alert],
        "photos": [.alert],
        "notes": [.alert],
        "bank": [.alert],
        "chats": [.alert],
        "kindergarten": [.alert],
        "car": [.alert, .call],
        "pets": [.alert],
        "weather": [.alert],
        "shopping": [.alert],
        "passwords": [.alert],
    ]

    // MARK: Passwords (a vault's tab: monograms, statuses, previews, a call to action, pages)

    /// A saved login of the demo: the site's name (an `.example` address, never translated) and its sign-in address.
    static let demoLogins: [(id: String, site: String, address: String?)] = [
        ("l1", "greenmarket.example", "shop.greenmarket.example"), ("l2", "library.example", nil),
        ("l3", "cinema.example", "tickets.cinema.example"), ("l4", "schoolportal.example", nil),
        ("l5", "bank.example", "online.bank.example"), ("l6", "power.example", "account.power.example"),
        ("l7", "kidsclub.example", nil), ("l8", "travel.example", "my.travel.example"),
    ]

    /// The computer the demo family's assistants sign in through.
    static let demoComputer = "alice-macbook"

    /// A login's "Edit": the vault's `edit` form, at the top right of its page and in its row's menus.
    static let demoLoginEdit = TabAction(id: "edit", title: tr("Edit"), form: editLoginForm, icon: "pencil")

    /// A login's or the computer's actions; a login row also carries "Edit" (`withEdit`), which its page draws at the
    /// top right instead.
    static func demoPasswordActions(login: Bool, withEdit: Bool = false) -> [TabAction] {
        login
            ? [TabAction(id: "show", title: tr("Show on iPhone"), icon: "faceid")]
                + (withEdit ? [demoLoginEdit] : [])
                + [TabAction(id: "delete", title: tr("Delete login"), style: .destructive,
                             confirm: tr("Delete this login?"), icon: "trash")]
            : [TabAction(id: "reset", title: tr("Forget login choices"),
                         confirm: tr("Forget the login choices of %@? It asks you to pick each login again.", demoComputer),
                         icon: "reset"),
               TabAction(id: "delete", title: tr("Disconnect"), style: .destructive,
                         confirm: tr("Disconnect this computer?"), icon: "disconnect")]
    }

    static func demoPasswordSections() -> [TabSection] {
        let logins = demoLogins.map { login in
            TabRow(id: login.id, title: login.site, subtitle: login.address,
                   actions: demoPasswordActions(login: true, withEdit: true), page: true,
                   lead: .monogram(String(login.site.prefix(1)), key: login.site))
        }
        func activity(_ id: String, _ status: String, _ tone: TabTone, _ site: String, _ when: String, _ what: String)
            -> TabRow {
            TabRow(id: id, title: site, subtitle: tr(what), detail: tr(when), lead: .symbol(status, tone: tone))
        }
        return [
            TabSection(id: "connections", title: tr("Connections"), rows: [
                TabRow(id: "c1", title: demoComputer, badge: TabBadge(text: tr("online"), tone: .success),
                       actions: demoPasswordActions(login: false), page: true, lead: .symbol("laptop")),
                TabRow(id: "pair", title: tr("Connect a computer"),
                       actions: [TabAction(id: "pair", title: tr("Connect a computer"), form: pairForm, icon: "link")],
                       lead: .symbol("link", tone: .accent), tap: "pair"),
            ]),
            TabSection(id: "logins", title: tr("Logins"), rows: logins, preview: 4),
            TabSection(id: "activity", title: tr("Activity"), footer: tr("In the last 24 hours."), rows: [
                activity("a1", "done", .success, "greenmarket.example", "16 min ago", "signed in · Claude"),
                activity("a2", "skipped", .neutral, "greenmarket.example", "20 min ago", "timed out · Claude"),
                activity("a3", "done", .success, "library.example", "33 min ago", "signed in · ChatGPT"),
                activity("a4", "failed", .danger, "bank.example", "2 h ago", "refused · Claude"),
                activity("a5", "done", .success, "cinema.example", "5 h ago", "signed in · Claude"),
            ], preview: 3),
        ]
    }

    /// The page of a row of the demo's tabs that has one (the passwords module's computer and logins).
    static func demoTabPage(_ module: String, section: String, row: String, now: Date) -> TabPage? {
        guard module == "passwords" else { return nil }
        if section == "connections", row == "c1" {
            return TabPage(title: demoComputer, badge: TabBadge(text: tr("online"), tone: .success), blocks: [
                TabBlock(type: "facts", facts: [
                    TabFact(label: tr("Connected"), value: demoDateFormatter("d MMM").string(from: now.addingTimeInterval(-4 * 86400))),
                    TabFact(label: tr("Works through"), value: tr("Browser extension")),
                    TabFact(label: tr("Last sign-in"), value: "\(tr("16 min ago")) · greenmarket.example"),
                ]),
            ], actions: demoPasswordActions(login: false), lead: .symbol("laptop"))
        }
        guard section == "logins", let login = demoLogins.first(where: { $0.id == row }) else { return nil }
        let first = login.id == "l1"
        return TabPage(title: login.site, subtitle: login.address, blocks: [
            TabBlock(type: "facts", facts: [
                TabFact(label: tr("Last sign-in"), value: first ? "\(tr("16 min ago")) · Claude" : tr("Not used yet")),
                TabFact(label: tr("Assistants use it next"), value: tr(first ? "Yes" : "No")),
            ]),
        ], actions: demoPasswordActions(login: true), edit: demoLoginEdit,
           lead: .monogram(String(login.site.prefix(1)), key: login.site))
    }

    /// The passwords module's forms, with a vault's words (its manifest's `add`, `edit` and `pair`): the login and the
    /// password sealed to the person's iPhone, the code from the computer scanned or typed.
    static let demoPasswordForms: [String: ModuleForm] = {
        func text(_ english: String) -> LocalizedText { LocalizedText(["en": tr(english)]) }
        func site(required: Bool) -> FormField {
            FormField(key: "site", label: text("Website"), type: .text, required: required, autocomplete: "url",
                      help: text("Several addresses, separated by spaces."))
        }
        func login(required: Bool) -> FormField {
            FormField(key: "login", label: text("Username"), type: .sealed, required: required, autocomplete: "username",
                      seal: FieldRule.deviceSeal)
        }
        func password(required: Bool, help: LocalizedText? = nil) -> FormField {
            FormField(key: "password", label: text("Password"), type: .sealed, required: required,
                      autocomplete: "current-password", seal: FieldRule.deviceSeal, help: help)
        }
        let alias = FormField(key: "alias", label: text("Short name"), type: .text,
                              help: text("What assistants call this login. Empty: the site's name."))
        let hint = FormField(key: "hint", label: text("Hint"), type: .text,
                             help: text("Only you see it when approving, e.g. “work”."))
        return [
            deviceForm: ModuleForm(id: deviceForm, title: text("Add a login"), submit: text("Add"),
                                   fields: [site(required: true), login(required: true), password(required: true),
                                            alias, hint]),
            editLoginForm: ModuleForm(
                id: editLoginForm, title: text("Change login"),
                fields: [site(required: false), login(required: false),
                         password(required: false,
                                  help: text("Leave the username and password empty to keep them; to replace them, fill in both.")),
                         alias, hint]),
            pairForm: ModuleForm(
                id: pairForm, title: text("Connect a computer"),
                description: text("On the computer, open Passwords in Paseo and press Connect: a QR code appears."),
                submit: text("Connect"),
                fields: [FormField(key: "code", label: text("Code from the computer"), type: .text, required: true,
                                   scan: FormFieldScan.qr, pins: FormFieldPins.receiver)]),
        ]
    }()

    /// The demo's own document actions: the diary's with icons (the header draws them as glass circles), and the
    /// passwords module's "Add a login", as a vault has it.
    static let demoDocActions: [String: [TabAction]] = [
        "school": [TabAction(id: "add_note", title: tr("Add a note"), form: noteForm, icon: "plus"),
                   TabAction(id: "portal_login", title: tr("Portal login"), form: loginForm, icon: "key")],
        "passwords": [TabAction(id: "add", title: tr("Add a login"), form: deviceForm, icon: "plus")],
    ]

    /// The demo's forms: the mock's, and the passwords module's.
    static let demoForms: [String: [String: ModuleForm]] = forms.merging(["passwords": demoPasswordForms]) { a, _ in a }

    static let demoTabEmpty = TabEmpty(title: tr("All caught up"), text: tr("Nothing new right now."))
}

extension FakeCatalog {
    /// The demo family's modules, in English (`FakeData.tr`).
    static let demo = FakeCatalog(
        known: FakeData.demoKnown, releases: FakeData.demoReleases, tabs: FakeData.demoTabs, notify: FakeData.demoNotify,
        docActions: FakeData.demoDocActions, forms: FakeData.demoForms, tabEmpty: FakeData.demoTabEmpty,
        words: Words(gone: FakeData.tr("This is gone: reload the tab."), marked: FakeData.tr("Marked as read"),
                     deleted: FakeData.tr("Deleted"), unavailable: FakeData.tr("This action is not in the demo."),
                     done: FakeData.tr("Done")),
        pinnedByDefault: FakeData.demoPinned,
        generic: { FakeData.demoGenericManifest($0) }, tabSections: { id, now in FakeData.demoTabSections(id, now: now) },
        tabPage: { id, section, row, now in FakeData.demoTabPage(id, section: section, row: row, now: now) })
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
        let label = demoDateFormatter("EEE, d MMM")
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
            task("t1", "👧", tr("Check Bella's homework"),
                 text: tr("See whether Bella finished her maths homework and packed her bag for tomorrow. If not, sit down together for 20 minutes."),
                 18, 30, people: ["alice", "bella"], alert: "call"),
            task("t2", "🗑️", tr("Take out the trash"), 19, 0, people: ["alice"], alert: "none", repeats: "weekly",
                 snoozed: true),
            task("t3", "🪴", tr("Water the plants"), 20, 30, people: [], alert: "none", page: false),
            task("t4", "🎟️", tr("Book the tickets for the school trip"),
                 text: tr("Two adults and one child. The sale ends on Friday."), day: 3, 19, 0, people: ["sam", "dana"],
                 alert: "call"),
            task("t5", "🎂", tr("Order the cake for Riley's party"), text: tr("Chocolate, for twelve guests."), day: 8,
                 10, 0, people: ["alice", "sam", "bella", "dana"], alert: "none"),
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
                .init(id: fam, name: tr("Our Family"), createdAt: ago(40 * D)),
                .init(id: hill, name: tr("Hilltop Family"), createdAt: ago(12 * D)),
                .init(id: river, name: tr("Riverside Family"), createdAt: ago(2 * H)),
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
                .init(id: "bank", repo: "github.com/example/bank-module", path: "",
                      commit: commitOf("bank-1.2.0"), prevCommit: commitOf("bank-1.1.0"), tag: "v1.2.0", prevTag: "v1.1.0", state: .running, deployedAt: ago(6 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoBank),
                .init(id: "chats", repo: "github.com/example/chats-module", path: "",
                      commit: commitOf("chats-0.7.0"), prevCommit: commitOf("chats-0.6.0"), tag: "v0.7.0", prevTag: "v0.6.0", state: .running, deployedAt: ago(4 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoChats),
                .init(id: "kindergarten", repo: "github.com/example/kindergarten-module", path: "",
                      commit: commitOf("kindergarten-1.1.0"), prevCommit: commitOf("kindergarten-1.0.0"), tag: "v1.1.0", prevTag: "v1.0.0", state: .running, deployedAt: ago(9 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoKindergarten),
                .init(id: "car", repo: "github.com/example/car-module", path: "",
                      commit: commitOf("car-0.5.0"), prevCommit: commitOf("car-0.4.0"), tag: "v0.5.0", prevTag: "v0.4.0", state: .running, deployedAt: ago(7 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoCar),
                .init(id: "pets", repo: "github.com/example/pets-module", path: "",
                      commit: commitOf("pets-0.2.0"), prevCommit: commitOf("pets-0.1.0"), tag: "v0.2.0", prevTag: "v0.1.0", state: .running, deployedAt: ago(11 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoPets),
                .init(id: "weather", repo: "github.com/example/weather-module", path: "",
                      commit: commitOf("weather-1.0.3"), prevCommit: commitOf("weather-1.0.2"), tag: "v1.0.3", prevTag: "v1.0.2", state: .running, deployedAt: ago(13 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoWeather),
                .init(id: "shopping", repo: "github.com/example/shopping-list-module", path: "",
                      commit: commitOf("shopping-1.0.0"), tag: "v1.0.0", state: .running, deployedAt: ago(3 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoShopping),
                .init(id: "passwords", repo: "github.com/example/passwords-module", path: "",
                      commit: commitOf("passwords-1.0.0"), tag: "v1.0.0", state: .running, deployedAt: ago(1 * D),
                      visibility: Visibility(all: false, accounts: [fam]), manifest: demoPasswords),
            ],
            switches: [
                .init(account: fam, module: "reminders", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "school", enabled: true, set: ["login": true, "password": true], healthy: true),
                .init(account: fam, module: "photos", enabled: true, set: ["login": true, "password": true], healthy: true,
                      access: .selected(["per_sam"])),
                .init(account: fam, module: "notes", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "bank", enabled: true, set: ["login": true, "password": true], healthy: true),
                .init(account: fam, module: "chats", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "kindergarten", enabled: true, set: ["login": true, "password": true],
                      healthy: true),
                .init(account: fam, module: "car", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "pets", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "weather", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "shopping", enabled: true, set: [:], healthy: true),
                .init(account: fam, module: "passwords", enabled: true, set: [:], healthy: true),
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
                "github.com/example/school-portal-module@main",
                "github.com/example/weather-module@main,stable",
                "github.com/example/pets-module@main",
                "github.com/example/bank-module@main,stable",
                "github.com/example/chats-module@main",
                "github.com/example/kindergarten-module@main,stable",
                "github.com/example/car-module@main",
                "github.com/example/shopping-list-module@main",
                "github.com/example/passwords-module@main",
            ],
            alerts: [],
            telegram: ("", ""),
            watched: [])
        s.push = .seed(.demo, now: now)
        s.push.tasks = demoTasks(now: now)
        s.push.tasksModule = "reminders"
        // Alice saved her «all in one» card before the weather module came: it is on the card, new and unticked.
        let onCard = ["bank", "car", "chats", "kindergarten", "notes", "passwords", "pets", "photos", "reminders",
                      "school", "shopping"]
        s.bundleChoices["per_alice"] = FakeHub.MBundleChoice(ticked: onCard, seen: onCard)
        return s
    }
}

extension FakeHub {
    /// The family of the tasks sample, the viewer first: id, name, whether it is the viewer.
    var taskPeople: [(id: String, name: String, me: Bool)] {
        db.scenario.usesDemoData
            ? [("alice", tr("You"), true), ("sam", "Sam", false), ("bella", "Bella", false), ("riley", "Riley", false),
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

extension FakeHub {
    /// The icons this hub's scenario serves: the demo's own, or the web mocks'.
    var iconTable: [String: (hash: String, png: String)] { db.scenario.usesDemoData ? FakeData.demoIcons : FakeData.icons }
}
