import Foundation

/// DEBUG launch argument of the module tabs, for screenshots (Release ignores it), next to the app's own
/// (`App/DebugLaunch.swift`):
///
/// - `-fakeTabConfirm <module>:<section>:<row>:<action>`: once that module's tab has its document, asks the action's
///   `confirm` question, as a swipe would (for example `school:messages:m1:delete`).
/// - `-fakeTabForm <module>:<action>`: once that module's tab has its document, opens that document action's form, as
///   its header button would (for example `school:portal_login`).
/// - `-fakeTabSection <module>:<section>`: once that module's tab has its document, pushes that section's own page, as
///   «Show all» would (for example `passwords:logins` in the demo); `-fakeTabSearch <text>` types the text into its
///   search field.
/// - `-fakeTabSectionFocus YES`: that section's page opens with its search focused, as the header's magnifier opens it.
/// - `-fakeNoAutoFaceID YES`: a confirmation in a form's sheet never starts Face ID by itself (screenshots of it).
/// - `-fakeTabPage <module>:<section>:<row>`: once that module's tab has its document, pushes that row's page (for
///   example `school:today:t1` on `-fakePeople YES`); with `-fakeTabPageEdit YES` the page then opens its "Edit" form.
enum ModuleTabDebug {
    #if DEBUG
    /// Set once the launch's confirmation keys are made (and a `-fakePrefill` login kept): a form sealed to the device
    /// is read only after that, so its first read finds the keys and the bundle.
    @MainActor static var confirmsStaged = false

    /// Waits up to 10 s for `confirmsStaged` when the launch makes confirmation keys.
    @MainActor
    private static func waitForConfirms() async {
        let defaults = UserDefaults.standard
        guard defaults.string(forKey: "fakeConfirmKeys") == "YES" || defaults.string(forKey: "fakePrefill") != nil
            || defaults.string(forKey: "fakePairing") != nil else { return }
        for _ in 0..<200 where !confirmsStaged { try? await Task.sleep(for: .milliseconds(50)) }
    }

    @MainActor
    static func stage(_ model: ModuleTabModel) async {
        await openForm(model)
        guard let spec = UserDefaults.standard.string(forKey: "fakeTabConfirm") else { return }
        let parts = spec.split(separator: ":").map(String.init)
        guard parts.count == 4, parts[0] == model.moduleID else { return }
        for _ in 0..<100 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        // A row the launch adds later (a saved login of `-fakePrefill`) comes with a later read.
        for _ in 0..<40 where model.screen?.row(section: parts[1], row: parts[2]) == nil {
            try? await Task.sleep(for: .milliseconds(250))
            await model.load(force: true)
        }
        guard let row = model.screen?.row(section: parts[1], row: parts[2]),
              let action = row.actions.first(where: { $0.id == parts[3] }) else { return }
        try? await Task.sleep(for: .milliseconds(300))
        // A tab scrolled at launch asks once the scroll is done: the question points at its row.
        if UserDefaults.standard.string(forKey: "fakeTabScroll") != nil { try? await Task.sleep(for: .milliseconds(1400)) }
        await waitForConfirms()
        model.choose(action, on: row)
    }

    @MainActor
    static func openPage(_ model: ModuleTabModel, push: (RowPageRoute) -> Void) async {
        guard let spec = UserDefaults.standard.string(forKey: "fakeTabPage") else { return }
        let parts = spec.split(separator: ":").map(String.init)
        guard parts.count == 3, parts[0] == model.moduleID else { return }
        for _ in 0..<100 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        // The tab's stack may be rebuilt while the account settles: push again (the caller ignores a push when a
        // page is already up).
        for _ in 0..<4 {
            try? await Task.sleep(for: .milliseconds(600))
            push(RowPageRoute(section: parts[1], row: parts[2]))
        }
    }

    @MainActor
    static func openSection(_ model: ModuleTabModel, push: (SectionPageRoute) -> Void) async {
        guard let spec = UserDefaults.standard.string(forKey: "fakeTabSection") else { return }
        let parts = spec.split(separator: ":").map(String.init)
        guard parts.count == 2, parts[0] == model.moduleID else { return }
        for _ in 0..<100 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        for _ in 0..<4 {
            try? await Task.sleep(for: .milliseconds(600))
            push(SectionPageRoute(section: parts[1],
                                  focused: UserDefaults.standard.string(forKey: "fakeTabSectionFocus") == "YES"))
        }
    }

    /// `-fakeTabScroll <section>`: once the tab has its document, scrolls that section to the top (the lower half of a
    /// long tab, for screenshots).
    @MainActor
    static func scroll(_ model: ModuleTabModel, to: (String) -> Void) async {
        guard let section = UserDefaults.standard.string(forKey: "fakeTabScroll") else { return }
        for _ in 0..<100 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        try? await Task.sleep(for: .milliseconds(900))
        to(section)
    }

    /// `-fakeTabSearch`: the text a section page's search field starts with.
    static var sectionSearch: String { UserDefaults.standard.string(forKey: "fakeTabSearch") ?? "" }

    @MainActor
    static func stagePage(_ model: RowPageModel) async {
        guard UserDefaults.standard.string(forKey: "fakeTabPageEdit") == "YES" else { return }
        for _ in 0..<100 where model.page == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        try? await Task.sleep(for: .milliseconds(300))
        model.edit()
    }

    @MainActor
    private static func openForm(_ model: ModuleTabModel) async {
        guard let spec = UserDefaults.standard.string(forKey: "fakeTabForm") else { return }
        let parts = spec.split(separator: ":").map(String.init)
        guard parts.count == 2, parts[0] == model.moduleID else { return }
        for _ in 0..<400 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        // The document of the last launch's snapshot shows first, and may not have the action yet: wait for a read.
        for _ in 0..<200 where model.screen?.actions.contains(where: { $0.id == parts[1] }) != true {
            try? await Task.sleep(for: .milliseconds(50))
        }
        guard let action = model.screen?.actions.first(where: { $0.id == parts[1] }) else { return }
        try? await Task.sleep(for: .milliseconds(300))
        // A form sealed to the device needs this iPhone's keys, which `-fakeConfirmKeys` makes once the tabs show.
        if UserDefaults.standard.string(forKey: "fakeConfirmKeys") == "YES" { try? await Task.sleep(for: .seconds(2)) }
        await waitForConfirms()
        model.chooseDocument(action)
    }
    #endif
}
