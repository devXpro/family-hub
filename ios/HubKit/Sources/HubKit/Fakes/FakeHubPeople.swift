import Foundation

// FakeHub's people-and-pages sample (the tab redesign, docs/CONTRACT.md "Tabs"): with `offerPeoplePages()` the school
// diary's tab becomes a made-up list of family tasks: rows with people, rows that have a page of their own (a text, a
// facts card and a people card, and buttons), a row with actions and no page, and a header "+" (an icon action) that
// opens a form with an emoji, a title, a text area, a date-time, a people field (the family, offered per opening) and
// two choices (a segmented one, and a menu). "Edit" on a page opens the same form with the task's values.
//
// Not real: the module (a task is kept in memory for the family), and the checks of a hub that does not know the new
// field types (the fake always does).
//
// The demo's reminders are this module (FakeHubDemo.swift), so its words go through `FakeData.tr`.

/// A form's values as the fake hub received them, for the UI tests' record (`FakeFormPost`).
extension FakeFormPost {
    /// `key=value` pairs sorted by key, joined with ";" (a newline written as `\n`): the values as sent.
    public var valuesLine: String {
        request.values.sorted { $0.key < $1.key }
            .map { "\($0.key)=\($0.value.replacingOccurrences(of: "\n", with: "\\n"))" }.joined(separator: ";")
    }
}

extension FakeHub {
    /// A task of the sample module.
    struct MTask: Sendable {
        var id: String
        var emoji: String
        var title: String
        var text: String
        /// RFC 3339 with the offset.
        var when: String
        /// The day shown after the time ("Mon, 14 Dec"); nil: today.
        var day: String?
        var people: [String]
        var alert: String
        var repeatRule: String
        var snoozed = false
        var paused = false
        var page = true

        /// "21:15" of `when`.
        var time: String { when.count >= 16 ? String(when.dropFirst(11).prefix(5)) : "" }
        var later: Bool { day != nil }
    }

    /// The family of the sample, the viewer first: id, name, whether it is the viewer.
    static let samplePeople: [(id: String, name: String, me: Bool)] = [
        ("alice", "You", true), ("bella", "Bella", false), ("carlos", "Carlos", false), ("dana", "Dana", false),
    ]

    static var sampleTasks: [MTask] {
        [
            MTask(id: "t1", emoji: "👧", title: "Check Bella's homework",
                  text: "See whether Bella did her maths homework and packed her bag for tomorrow. If not, sit down together for 20 minutes.",
                  when: "2026-12-12T21:15:00+01:00", day: nil, people: ["alice", "bella"], alert: "call",
                  repeatRule: "none"),
            MTask(id: "t2", emoji: "🗑️", title: "Take out the trash", text: "", when: "2026-12-12T20:57:00+01:00",
                  day: nil, people: ["alice"], alert: "none", repeatRule: "weekly", snoozed: true),
            MTask(id: "t3", emoji: "🪴", title: "Water the plants", text: "", when: "2026-12-12T21:30:00+01:00",
                  day: nil, people: [], alert: "none", repeatRule: "none", page: false),
            MTask(id: "t4", emoji: "🎟️",
                  title: "Buy tickets to the amusement park for the whole family before the weekend sale ends",
                  text: "Two adults and two children.", when: "2027-03-01T19:00:00+01:00", day: "Mon, 1 Mar 2027",
                  people: ["bella", "carlos", "dana"], alert: "call", repeatRule: "none"),
        ]
    }

    // MARK: Switch for tests

    /// The school diary's tab becomes the people-and-pages sample, with its "+" header action and its form.
    public func offerPeoplePages() {
        db.push.tasks = Self.sampleTasks
    }

    // MARK: The module

    /// The sample's people as a row or a page carries them, with the colour the hub gives each by the family's order
    /// (`PeoplePalette.familyOrder`: the people are listed by when they joined). The viewer is named by the word for
    /// "you" but keeps the initial of their own name (Alice), as a real module sends it.
    func taskPersons(_ task: MTask) -> [TabPerson] {
        taskPeople.enumerated().filter { task.people.contains($0.element.id) }.map { i, p in
            TabPerson(id: p.id, name: p.name, initial: p.me ? "A" : nil, me: p.me,
                      color: PeoplePalette.familyOrder[i % PeoplePalette.familyOrder.count])
        }
    }

    func taskRows(_ section: String) -> [TabRow] {
        (db.push.tasks ?? []).filter { $0.later == (section == "later") }.map { task in
            // A reminder only for the viewer carries no people, as a real module sends it; a shared one names everyone.
            let everyone = taskPersons(task)
            let people = everyone.count == 1 && everyone[0].me ? [] : everyone
            var actions = [TabAction(id: "done", title: tr("Done"))]
            if task.page { actions.append(TabAction(id: "delete", title: tr("Delete"), style: .destructive,
                                                    confirm: tr("Delete this task?"))) }
            // The day of a later task goes before its time on the meta line ("Mon, 14 Dec, 19:00").
            return TabRow(id: task.id, title: task.title, detail: task.day.map { "\($0), \(task.time)" } ?? task.time,
                          emoji: task.emoji, badge: taskBadge(task, call: false), actions: actions, people: people,
                          page: task.page)
        }
    }

    private func taskBadge(_ task: MTask, call: Bool) -> TabBadge? {
        if task.paused { return TabBadge(text: tr("paused")) }
        if task.snoozed { return TabBadge(text: tr("snoozed"), tone: .warning) }
        return call && task.alert == "call" ? TabBadge(text: tr("call"), tone: .accent) : nil
    }

    func taskSections() -> [TabSection] {
        [TabSection(id: "today", title: tr("Today"), rows: taskRows("today")),
         TabSection(id: "later", title: tr("Later"), rows: taskRows("later"))].filter { !$0.rows.isEmpty }
    }

    func taskActions(_ task: MTask) -> [TabAction] {
        [TabAction(id: "done", title: tr("Done")), TabAction(id: "snooze", title: tr("Snooze")),
         task.paused ? TabAction(id: "resume", title: tr("Resume")) : TabAction(id: "pause", title: tr("Pause")),
         TabAction(id: "delete", title: tr("Delete task"), style: .destructive, confirm: tr("Delete this task?"))]
    }

    /// The actions an opener (a row's action or the page's "Edit") may name.
    func taskOpenerActions(_ opener: TabActionRequest) -> [TabAction] {
        guard let task = db.push.tasks?.first(where: { $0.id == opener.row }) else { return [] }
        return taskActions(task) + [TabAction(id: "edit", title: tr("Edit"), form: FakeData.taskForm)]
    }

    public func tabPage(moduleID: String, language: String, section: String, row: String) async throws -> TabPage {
        try await gate()
        if db.push.pageLatency > .zero { try await Task.sleep(for: db.push.pageLatency) }
        return try pageNow(moduleID: moduleID, section: section, row: row)
    }

    /// A row's page as the module has it now (no latency, no gate: the batch route's entries).
    func pageNow(moduleID: String, section: String, row: String) throws -> TabPage {
        let v = try viewer()
        _ = try tabModule(v, moduleID)
        if let page = elementsPage(moduleID, section: section, row: row) { return page }
        if moduleID != db.push.tasksModule || db.push.tasks == nil {
            // A catalogue module's page: while its row is still in the tab and says `page`.
            guard tabSections(v, moduleID).first(where: { $0.id == section })?.rows.contains(where: { $0.id == row && $0.page })
                    == true,
                  let page = catalog.tabPage(moduleID, section, row, now())
            else { throw fail(404, "gone", catalog.words.gone) }
            return page
        }
        guard moduleID == db.push.tasksModule, let task = db.push.tasks?.first(where: { $0.id == row && $0.page }),
              taskRows(task.later ? "later" : "today").contains(where: { $0.id == row })
        else { throw fail(404, "gone", tr("This task is gone.")) }
        let people = taskPersons(task)
        let status = tr(task.paused ? "paused" : task.snoozed ? "snoozed" : "waiting")
        let repeatLabel = FakeData.taskRepeats.first { $0.id == task.repeatRule }?.label ?? tr("No")
        let next = task.day ?? FakeData.tr("today, %@", task.time)
        var blocks: [TabBlock] = []
        if !people.isEmpty { blocks.append(TabBlock(type: "people", title: tr("For whom"), people: people)) }
        if !task.text.isEmpty { blocks.append(TabBlock(type: "text", title: tr("Text"), text: task.text)) }
        blocks.append(TabBlock(type: "facts", title: tr("When"), facts: [
            TabFact(label: tr("Next"), value: next),
            TabFact(label: tr("Repeat"), value: repeatLabel), TabFact(label: tr("Status"), value: status),
        ]))
        return TabPage(emoji: task.emoji, title: task.title, subtitle: next,
                       badge: taskBadge(task, call: true) ?? (task.alert == "call" ? TabBadge(text: tr("call"), tone: .accent)
                                                                                    : nil),
                       blocks: blocks, actions: taskActions(task),
                       edit: TabAction(id: "edit", title: tr("Edit"), form: FakeData.taskForm))
    }

    /// A row's action of the sample: the answer, or nil when the sample does not hold it.
    func taskAction(_ v: MPerson, _ moduleID: String, _ request: TabActionRequest) throws -> TabActionResult? {
        guard var tasks = db.push.tasks, request.section != "" else { return nil }
        func refuse(_ message: String) -> HubError { HubError(code: .actionRefused, status: 422, message: message) }
        guard let i = tasks.firstIndex(where: { $0.id == request.row }),
              taskOpenerActions(request).contains(where: { $0.id == request.action })
        else { throw refuse(tr("This task is gone: reload the tab.")) }
        let toast: String
        switch request.action {
        case "done": tasks.remove(at: i); toast = tr("Done")
        case "delete": tasks.remove(at: i); toast = tr("Deleted")
        case "snooze": tasks[i].snoozed = true; toast = tr("Snoozed")
        case "pause": tasks[i].paused = true; toast = tr("Paused")
        case "resume": tasks[i].paused = false; toast = tr("Resumed")
        default: throw refuse(tr("This action is not in the demo."))
        }
        db.push.tasks = tasks
        return TabActionResult(document: tabDocument(v, moduleID), toast: toast)
    }

    /// The task form as the module answers it: the family offered per opening, the task's values when editing.
    func taskForm(_ form: ModuleForm, opener: TabActionRequest, language: String) throws -> ModuleForm {
        var form = form
        let task: MTask
        if opener.row.isEmpty {
            task = MTask(id: "", emoji: "🔔", title: "", text: "", when: "2027-03-02T09:00:00+01:00", day: nil,
                         people: ["alice"], alert: "call", repeatRule: "none")
        } else if let found = db.push.tasks?.first(where: { $0.id == opener.row }) {
            task = found
        } else {
            throw HubError(code: .formRefused, status: 422, message: tr("This task is gone."))
        }
        form.fields = form.fields.map { f in
            var f = f
            switch f.key {
            case "emoji": f.value = task.emoji
            case "title": f.value = task.title
            case "text": f.value = task.text
            case "when": f.value = task.when
            case "people":
                f.options = taskPeople.map {
                    FormOption(id: $0.id, label: $0.name, initial: $0.me ? "A" : nil, me: $0.me)
                }
                f.value = taskPeople.map(\.id).filter { task.people.contains($0) }.joined(separator: ",")
            case "alert": f.value = task.alert
            case "repeat": f.value = task.repeatRule
            default: break
            }
            return f
        }
        return form
    }

    /// The hub's checks of the new field types, before the module hears of the values.
    func checkNewFieldValue(_ field: FormField, _ value: String, form: ModuleForm) throws {
        switch field.type {
        case .textarea:
            guard value.count <= 4000 else { throw fail(400, "invalid", "\(field.key) is too long") }
        case .emoji:
            let emoji = value.unicodeScalars.contains { $0.properties.isEmojiPresentation || ($0.properties.isEmoji && $0.value > 0xFF) }
            guard value.isEmpty || (value.count == 1 && emoji)
            else { throw fail(400, "invalid", "\(field.key) must be one emoji") }
        case .choice, .people:
            let ids = value.isEmpty ? [] : value.split(separator: ",", omittingEmptySubsequences: false).map(String.init)
            guard ids.count <= 20, Set(ids).count == ids.count, !ids.contains(""),
                  field.type == .people || ids.count <= 1
            else { throw fail(400, "invalid", "\(field.key) is not a list of option ids") }
            let own = Set(((FakeData.taskFormDefinition.fields.first { $0.key == field.key })?.options ?? []).map(\.id))
            if field.type == .choice, !ids.allSatisfy(own.contains) {
                throw fail(400, "invalid", "\(field.key) names an option the manifest does not have")
            }
        default: break
        }
    }

    /// "New task" and a task's "Edit" (the sample module's own checks and answer).
    func saveTask(_ v: MPerson, _ moduleID: String, _ values: [String: String], opener: TabActionRequest) throws
        -> TabActionResult {
        func refused(_ message: String, field: String) -> HubError {
            HubError(code: .formRefused, status: 422, message: message, details: ["field": .string(field)])
        }
        let title = (values["title"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !title.isEmpty else { throw refused(tr("Write the title."), field: "title") }
        let ids = (values["people"] ?? "").split(separator: ",").map(String.init)
        guard ids.allSatisfy({ id in taskPeople.contains { $0.id == id } }) else {
            throw refused(tr("Someone in the list is not in the family."), field: "people")
        }
        guard !ids.isEmpty else { throw refused(tr("Pick at least one person."), field: "people") }
        var tasks = db.push.tasks ?? []
        var task = tasks.first { $0.id == opener.row } ?? MTask(id: "t\(tasks.count + 10)", emoji: "", title: "", text: "",
                                                                  when: "", day: nil, people: [], alert: "call",
                                                                  repeatRule: "none")
        task.emoji = values["emoji"] ?? ""
        task.title = title
        task.text = values["text"] ?? ""
        if let when = values["when"], !when.isEmpty {
            if when != task.when { task.day = nil }
            task.when = when
        }
        task.people = ids
        task.alert = values["alert"] ?? "call"
        task.repeatRule = values["repeat"] ?? "none"
        let toast: String
        if let i = tasks.firstIndex(where: { $0.id == task.id }) {
            tasks[i] = task
            toast = tr("Saved")
        } else {
            tasks.append(task)
            toast = tr("Added")
        }
        db.push.tasks = tasks
        return TabActionResult(document: tabDocument(v, moduleID), toast: toast)
    }
}

extension FakeData {
    static let taskForm = "task"
    static let addTaskAction = TabAction(id: "add", title: tr("New task"), form: taskForm, icon: "plus")

    static let taskRepeats: [(id: String, label: String)] = [
        ("none", tr("No")), ("daily", tr("Every day")), ("weekly", tr("Every week")), ("monthly", tr("Every month")),
    ]

    /// The sample's form, as the hub answers it before the module's state (the people come with the state).
    static let taskFormDefinition = ModuleForm(
        id: taskForm, title: LocalizedText(["en": tr("Task")]), submit: LocalizedText(["en": tr("Save")]),
        fields: [
            FormField(key: "emoji", label: LocalizedText(["en": tr("Emoji")]), type: .emoji),
            FormField(key: "title", label: LocalizedText(["en": tr("Title")]), type: .text, required: true),
            FormField(key: "text", label: LocalizedText(["en": tr("Text")]), type: .textarea),
            FormField(key: "when", label: LocalizedText(["en": tr("When")]), type: .datetime, required: true),
            FormField(key: "people", label: LocalizedText(["en": tr("For whom")]), type: .people, required: true),
            FormField(key: "alert", label: LocalizedText(["en": tr("How to remind")]), type: .choice, options: [
                FormOption(id: "call", label: tr("Call"), emoji: "📞"),
                FormOption(id: "none", label: tr("List only"), emoji: "🔕"),
            ]),
            FormField(key: "repeat", label: LocalizedText(["en": tr("Repeat")]), type: .choice,
                      options: taskRepeats.map { FormOption(id: $0.id, label: $0.label) }),
        ])
}
