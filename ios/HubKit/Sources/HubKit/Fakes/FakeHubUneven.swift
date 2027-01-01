import Foundation

// An uneven hub, for films of the app (ios/README.md, "The film"): the parts of one screen never arrive together, as
// on a weak network, and every call is told to a listener, so a film can say which answer a change on screen came from.

/// How long each call of an uneven hub takes: its own delay, the same every time, from 80 to 1100 ms (times `scale`).
public struct FakePace: Sendable, Hashable {
    /// Stretches every delay.
    public var scale: Double

    public init(scale: Double = 1) { self.scale = scale }

    /// The calls that meet on one screen, apart by hand (ms); every other call's delay comes from its name.
    private static let milliseconds: [String: Int] = [
        "discovery": 120, "me": 260, "account": 420, "tabPins": 520, "connections": 640, "setup": 740,
        "moduleStatus": 860, "moduleIcons": 300, "moduleIcon": 560, "bundle": 1100,
        "tunnel": 980, "passkeys": 340, "sessions": 800, "deviceLinks": 1040, "notifySettings": 700, "devices": 460,
        "accountAudit": 620, "adminAudit": 620,
        "adminAccounts": 380, "adminModules": 540, "keptModules": 700, "alerts": 860, "allowlist": 1020,
        "resources": 1100, "resourcesDisk": 660, "moduleResources": 1060, "adminWorkers": 780, "release": 940,
        "telegramSettings": 760, "plan": 600, "job": 200,
        "tab": 480, "tabPage": 640, "tabPages": 720, "form": 560,
        "pendingConfirms": 1000, "confirmDocument": 480, "confirmation": 480,
    ]

    /// The delay of a call (`name`, or `name:id` for a call made for several modules side by side, up to 240 ms apart).
    public func delay(_ call: String) -> Duration {
        let parts = call.split(separator: ":", maxSplits: 1).map(String.init)
        let name = parts.first ?? call
        var ms = Self.milliseconds[name] ?? 80 + Int(Self.hash(name) % 1021)
        if parts.count > 1 { ms = min(1100, ms + Int(Self.hash(parts[1]) % 4) * 80) }
        return .milliseconds(Int(Double(ms) * scale))
    }

    /// FNV-1a: the same in every process (Swift's own hash is not).
    private static func hash(_ text: String) -> UInt32 {
        text.utf8.reduce(0x811C_9DC5) { ($0 ^ UInt32($1)) &* 0x0100_0193 }
    }
}

extension FakeHub {
    /// Every call takes its own time from now on; nil: `latency` for all again.
    public func setPace(_ pace: FakePace?) { self.pace = pace }

    /// Tells `trace` every call as it starts and as its answer leaves.
    public func setTrace(_ trace: (@Sendable (_ call: String, _ starts: Bool) -> Void)?) { self.trace = trace }

    /// The film's data on the people-and-pages sample (`offerPeoplePages` first): a card over the list. With `changed`,
    /// what a hub looks like a day later: a reminder gone, one new, one with other words, another card, one more service.
    public func stageFilm(changed: Bool) {
        let open = TabAction(id: "open", title: "Open", url: "\(origin.string)/school")
        db.push.attention = changed
            ? TabAttention(title: "Dana is ill today: her lessons are cancelled, please pick her up before noon",
                           subtitle: "School · 7:40", tone: .danger, action: open)
            : TabAttention(title: "Bella has a maths test tomorrow", subtitle: "School · yesterday", action: open)
        db.modules.removeAll { $0.id == "notes" }
        db.switches.removeAll { $0.module == "notes" }
        guard db.push.tasks != nil else { return }
        var tasks = Self.sampleTasks
        guard changed else {
            db.push.tasks = tasks
            return
        }
        tasks.removeAll { $0.id == "t2" }
        if let i = tasks.firstIndex(where: { $0.id == "t3" }) { tasks[i].title = "Water the plants and the herbs" }
        tasks.insert(MTask(id: "t8", emoji: "🎁", title: "Wrap the present for Carlos", text: "Paper is in the hall.",
                           when: "2026-12-12T18:10:00+01:00", day: nil, people: ["alice", "dana"], alert: "call",
                           repeatRule: "none"), at: 0)
        db.push.tasks = tasks
        db.modules.append(MModuleSeed.notes(deployedAt: now().addingTimeInterval(-86_400)))
        db.switches.append(MSwitch(account: "acc_family", module: "notes", enabled: true, set: [:], healthy: true))
    }

    /// The school diary gets a section longer than its preview, whose rows have a menu with a form in it: a form opened
    /// from a section's own page.
    public func offerSectionForms() {
        guard let v = db.viewer.flatMap({ id in db.people.first { $0.id == id } }) else { return }
        let actions = [TabAction(id: "edit", title: "Edit", form: FakeData.noteForm),
                       TabAction(id: "delete", title: "Delete", style: .destructive, confirm: "Delete this note?")]
        let rows = ["Gym shoes on Friday", "Ask about the choir", "Return the library book", "Photo day", "Paint for art class"]
            .enumerated().map { TabRow(id: "w\($0.offset)", title: $0.element, emoji: "📝", actions: actions) }
        let notes = TabSection(id: "wall", title: "Notes", rows: rows, preview: 2)
        db.push.tabs["\(v.id) school"] = [notes] + tabSections(v, "school")
    }

    /// The school diary's header offers «Export» (the action kind `export`), for the checklist's sheet.
    public func offerExport() {
        db.push.docActions["school"] = [TabAction(id: "export", title: "Move logins", icon: "share", export: "logins")]
    }
}
