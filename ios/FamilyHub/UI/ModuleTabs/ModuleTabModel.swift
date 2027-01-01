import Foundation
import HubKit
import Observation
import SwiftUI

/// One module tab's data: the document the module wrote for this person, its reads and its actions, with the rules of
/// the web (CONTRACT.md "Tabs"): read on open, on pull, when the app returns and every `refresh_after` seconds while
/// visible; an action asks its `confirm` first, then the module answers with the document as it is now and perhaps a
/// toast, or refuses it with a sentence the person reads. An action with a form opens that form in a sheet
/// (`ModuleFormModel`); the document's own actions are the header's buttons, sent with no section and no row.
@Observable
@MainActor
final class ModuleTabModel {
    let moduleID: String
    let hub: ActiveHub
    private weak var app: AppModel?
    private let language: String

    /// The tab's label (the title until a document brings its own); the shell updates it.
    var label: String
    /// The last document the module wrote; nil before the first answer, and after the hub's error state.
    private(set) var document: TabDocument?
    /// The first read failed, or the hub says the module cannot show its tab now (`502 upstream`, ...).
    private(set) var loadError: (any Error)?
    /// An action's error, for `errorAlert`; a module's refusal is its own sentence.
    var error: (any Error)?
    /// An action waiting for the person's yes (`confirmationDialog`).
    var confirming: PendingAction?
    /// A row's link waiting for the person's yes: its host is shown first.
    var linking: PendingLink?
    /// A document action waiting for the person's yes (the header button's `confirmationDialog`).
    var confirmingDocument: TabScreen.Action?
    /// The form an action opened, shown in a sheet.
    var openForm: ModuleFormModel?
    /// Hands a tab's link to the system (Safari, or the app that claims it): the app has no embedded browser.
    @ObservationIgnored var opener: any URLOpener = SystemURLOpener()
    /// The checklist of a document export action, shown in a sheet.
    var exportList: ExportChecklistModel?
    /// How an export ended, when it is more than a toast (the logins not moved and why, or an error).
    var exportNotice: ExportNotice?
    /// Hands exported logins to another app: the system's Credential Exchange (tests use their own).
    @ObservationIgnored var exporter: any CredentialExporter = SystemCredentialExporter()
    /// A notice that waits for the checklist's sheet to close (an alert cannot show over it).
    @ObservationIgnored private var noticeAfterSheet: ExportNotice?
    private var isExporting = false

    /// The reads that follow an event (a confirmation or a form closed), at these times after it: at once, then twice
    /// more, as the module may learn the decision a moment later (the hub posts the result to it).
    @ObservationIgnored var followUpOffsets: [Duration] = [.zero, .milliseconds(1500), .seconds(4)]
    /// How the follow-ups wait (tests make it instant or hold it).
    @ObservationIgnored var followUpSleep: @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    /// The follow-up reads still to come; nil when there are none.
    @ObservationIgnored private(set) var followUp: Task<Void, Never>?

    /// The rows' pages in memory, with their revs («Screen = one frame»): a tap opens a page that is already here.
    @ObservationIgnored let pages: PageStore
    /// The last shape of a page seen in each section: a cold page's skeleton is drawn in it.
    @ObservationIgnored private(set) var shapes: [String: PageShape] = [:]
    /// The rev of `document` as the hub gave it (memory only): an unchanged tab answers 304.
    @ObservationIgnored private var documentRev: String?
    /// The rows with a page on screen now (each with its fingerprint), and the batch read that waits for them.
    @ObservationIgnored private var shownPageRows: [PageStore.Key: TabScreen.Row] = [:]
    @ObservationIgnored private var warmTask: Task<Void, Never>?
    /// A tap is opening a page: a second tap waits for it.
    @ObservationIgnored private var opening = false

    private var loadedAt: Date?
    private var isLoading = false
    /// A forced read was asked for while one was running: it runs once more when that one ends, so that a read begun
    /// before a confirmation or a form closed never leaves its older answer as the last word.
    private var rereadRequested = false
    private var isActing = false

    /// An action that has a `confirm` question.
    struct PendingAction: Identifiable, Equatable {
        let id = UUID()
        let row: TabScreen.Row
        let action: TabScreen.Action
    }

    /// A row's link.
    struct PendingLink: Identifiable, Equatable {
        let id = UUID()
        let host: String
        let url: URL
    }

    init(moduleID: String, label: String, hub: ActiveHub, app: AppModel?, language: String = AppLanguage.tag) {
        self.moduleID = moduleID
        self.label = label
        self.hub = hub
        self.app = app
        self.language = language
        // The document of the hub's snapshot first, read again by `load`.
        document = hub.snapshot?.tab(moduleID, language: language)
        pages = PageStore(reader: PageStore.Reader(single: { [hub, moduleID, language] key, rev in
            try await hub.call {
                try await $0.tabPage(moduleID: moduleID, language: language, section: key.section, row: key.row, rev: rev)
            }
        }, batch: { [hub, moduleID, language] rows in
            // Asked at read time: the discovery verdict may come after the model is made.
            guard hub.document?.tabPagesBatch == true else { throw HubError(code: .notFound, message: "no batch pages") }
            return try await hub.call { try await $0.tabPages(moduleID: moduleID, language: language, rows: rows) }
        }))
    }

    /// What the screen draws; nil while there is no document.
    var screen: TabScreen? {
        document.map { TabScreen($0, label: label, pages: hub.document?.tabPages == true) }
    }

    /// Seconds until the next read while the tab is on screen; 0: none.
    var refreshAfter: Int { document?.refreshAfter ?? 0 }

    // MARK: Reading

    /// Reads the document, unless the last read is under 10 s old (the app's rule, IA §1.3) and `force` is off.
    func load(force: Bool = false) async {
        // A newer read (a pull, a tick, an action's answer) supersedes the follow-ups still to come.
        if force { cancelFollowUps() }
        await read(force: force)
    }

    /// An event that may have changed the document happened (a confirmation or a form closed): reads now, again
    /// about 1.5 s later and again about 4 s later. Only for a screen that is shown: `cancelFollowUps` when it is not,
    /// and any newer forced read (a pull, a tick) cancels what is left.
    func readAfterEvent() {
        followUp?.cancel()
        followUp = Task { [weak self] in
            var waited = Duration.zero
            for offset in self?.followUpOffsets ?? [] {
                guard let self, !Task.isCancelled else { return }
                if offset > waited {
                    await followUpSleep(offset - waited)
                    waited = offset
                }
                guard !Task.isCancelled else { return }
                await read(force: true)
            }
        }
    }

    /// The screen went away: no read is left to come.
    func cancelFollowUps() {
        followUp?.cancel()
        followUp = nil
    }

    private func read(force: Bool) async {
        if !force, document != nil, let loadedAt, Date().timeIntervalSince(loadedAt) < 10 { return }
        guard !isLoading else {
            if force { rereadRequested = true }
            return
        }
        isLoading = true
        defer { isLoading = false }
        repeat {
            rereadRequested = false
            await fetch()
        } while rereadRequested && !Task.isCancelled
    }

    /// The next `load` reads again whatever the age of the last read (a confirmation closed meanwhile).
    func invalidate() {
        loadedAt = nil
        pages.markStale()
    }

    private func fetch() async {
        do {
            let rev = document == nil ? nil : documentRev
            let answer = try await hub.call { [moduleID, language] in
                try await $0.tab(moduleID: moduleID, language: language, rev: rev)
            }
            switch answer {
            case .fresh(let fresh, let rev):
                keep(fresh, rev: rev)
            case .same:
                // The document on screen is the module's answer now: nothing is drawn again.
                warmShownRows()
            }
            loadError = nil
            loadedAt = Date()
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            // The connection banner says it; what is on screen stays.
            if document == nil { loadError = error }
        } catch let error as HubError where error.code == .moduleOff || error.code == .notFound {
            // The module went away or was switched off: its document is forgotten, and the tab bar reads the account
            // again and drops the tab.
            document = nil
            pages.clear()
            loadError = error
            hub.keep { [moduleID] in $0.forgetTabs(moduleID) }
            await hub.refreshBadges()
        } catch {
            // The hub's error state, never a half-drawn tab: the module may refuse this person now (only it knows), so
            // nothing of the document stays, on screen or on disk.
            document = nil
            pages.clear()
            loadError = error
            hub.keep { [moduleID, language] in $0.setTab(moduleID, language: language, nil) }
        }
    }

    /// Shows a document the module wrote (only when it changed) and keeps it in the hub's snapshot.
    private func keep(_ fresh: TabDocument, rev: String?) {
        documentRev = rev
        if fresh != document { document = fresh }
        hub.keep { [moduleID, language] in $0.setTab(moduleID, language: language, fresh) }
        warmShownRows()
    }

    // MARK: Pages («Screen = one frame»)

    /// A row with a page came on screen, or went: the pages of the rows on screen are read ahead in one batch.
    func rowShown(_ row: TabScreen.Row, _ shown: Bool) {
        guard row.page else { return }
        let key = PageStore.Key(section: row.section, row: row.id)
        if shown { shownPageRows[key] = row } else { shownPageRows[key] = nil }
        if shown { warmShownRows() }
    }

    /// Reads the missing, old or changed pages of the rows on screen, after the cells settle (one batch for a screen).
    private func warmShownRows() {
        guard warmTask == nil, hub.document?.tabPagesBatch == true else { return }
        warmTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(60))
            guard let self, !Task.isCancelled else { return }
            warmTask = nil
            pages.prefetch(shownPageRows.compactMap { key, _ in fingerprint(key).map { (key, $0) } })
        }
    }

    /// The row as the document has it, hashed: a page read for another version of the row is read again.
    func fingerprint(_ key: PageStore.Key) -> Int? {
        document?.sections.first { $0.id == key.section }?.rows.first { $0.id == key.row }?.hashValue
    }

    /// A page was shown: its section's skeleton takes its shape.
    func remember(_ page: TabPage, section: String) {
        shapes[section] = PageShape(page)
    }

    /// The person tapped a row with a page: a page in memory opens at once, whole; otherwise its read starts and the
    /// push waits for it up to 120 ms, and then goes with the row's header (the page draws its skeleton).
    func openPage(_ row: TabScreen.Row, push: (RowPageRoute) -> Void) async {
        guard !opening else { return }
        opening = true
        defer { opening = false }
        let key = PageStore.Key(section: row.section, row: row.id)
        let route = RowPageRoute(section: row.section, row: row.id)
        if let held = pages.entry(key), pages.isFresh(key) || held.fingerprint == fingerprint(key) {
            // In memory for this version of the row: whole at once (a stale one is read again on the page, and its
            // words change in place).
            FlickerProbe.note("open rowPage hit")
            push(route)
            return
        }
        Task { [pages, fingerprint = fingerprint(key)] in _ = try? await pages.load(key, fingerprint: fingerprint) }
        // Whichever comes first: the page, or 120 ms (the read goes on; the page waits for it).
        let deadline = ContinuousClock.now.advanced(by: ScreenTiming.pushHold)
        repeat {
            try? await Task.sleep(for: .milliseconds(8))
        } while pages.entry(key) == nil && pages.isLoading(key) && ContinuousClock.now < deadline
        FlickerProbe.note(pages.entry(key) == nil ? "open rowPage cold" : "open rowPage held")
        push(route)
    }

    // MARK: Actions

    /// The person chose an action of a row (a swipe or the menu): what the app does itself (copy, a link, a live
    /// session), else its form, else the question first when it has one.
    func choose(_ action: TabScreen.Action, on row: TabScreen.Row) {
        // The snapshot's copy of an action the app runs itself: nothing until the fresh document brings it whole.
        guard !action.isHeld else { return }
        if let kind = action.kind {
            run(kind, title: action.title,
                opener: TabActionRequest(section: row.section, row: row.id, action: action.id))
        } else if let form = action.form {
            open(form, title: action.title, opener: TabActionRequest(section: row.section, row: row.id, action: action.id))
        } else if action.confirm != nil {
            confirming = PendingAction(row: row, action: action)
        } else {
            Task { await perform(action, on: row) }
        }
    }

    /// The person chose one of the document's own actions (a header button): its form, else the question first when
    /// it has one, else it is sent with no section and no row.
    func chooseDocument(_ action: TabScreen.Action) {
        guard !action.isHeld else { return }
        if let kind = action.kind {
            run(kind, title: action.title, opener: .document(action.id))
        } else if let form = action.form {
            open(form, title: action.title, opener: .document(action.id))
        } else if action.confirm != nil {
            confirmingDocument = action
        } else {
            Task { await perform(.document(action.id)) }
        }
    }

    /// The attention card's button: its action is a document action (no section, no row), of any kind.
    func chooseAttention() {
        guard let action = screen?.attention?.action else { return }
        chooseDocument(action)
    }

    /// What the app does itself for an action (UI0 §1.2): copies with the hub's capsule, opens the link (R9), opens
    /// the live session's viewer, or moves logins to another app (`opener` is the action: a row's or a page's moves its
    /// own login, the document's shows the checklist first; `title` is its title). Nothing is posted to the module.
    func run(_ kind: TabAction.Kind, title: String, opener: TabActionRequest) {
        switch kind {
        case .copy(let text):
            CopyFeedback.copy(text, app: app)
        case .url(let url):
            open(url)
        case .live(let session):
            // The viewer (`AppModel.openLive`), or the module's tab on a hub without it.
            Task { [app, moduleID, label] in await app?.openLive(module: moduleID, session: session, moduleName: label) }
        case .export(let export):
            startExport(export, title: title, opener: opener)
        }
    }

    /// «Yes» of a document action's question.
    func confirmDocument(_ action: TabScreen.Action) async {
        if confirmingDocument?.id == action.id { confirmingDocument = nil }
        await perform(.document(action.id))
    }

    /// «Yes» of the confirmation, with the action the dialog presented: the dialog closing may already have cleared
    /// `confirming` before this runs.
    func confirm(_ pending: PendingAction) async {
        if confirming?.id == pending.id { confirming = nil }
        await perform(pending.action, on: pending.row)
    }

    /// Sends the action. The module's answer replaces the document (or the tab is read again when it sends none), and
    /// its toast is shown in the app's capsule. A refusal (422) shows the module's sentence; the tab is then read again
    /// as the row may be gone.
    func perform(_ action: TabScreen.Action, on row: TabScreen.Row) async {
        await perform(TabActionRequest(section: row.section, row: row.id, action: action.id))
    }

    /// Sends an action of a row, or of the document (no section, no row).
    func perform(_ request: TabActionRequest) async {
        guard !isActing else { return }
        isActing = true
        defer { isActing = false }
        // What waited before the tap: a confirmation the answer names must be newer (R4).
        let context = confirmContext()
        do {
            let result = try await hub.call { [moduleID, language] in
                try await $0.tabAction(moduleID: moduleID, language: language, request)
            }
            await apply(result, context: context)
        } catch is CancellationError {
        } catch let error as HubError where error.code == .actionRefused {
            self.error = error
            await load(force: true)
        } catch {
            self.error = error
        }
    }

    /// The module's answer to an action or a form: its document replaces the old one (without one, the tab is read
    /// again), and its toast is shown in the app's capsule. An answer that names a confirmation the action just asked
    /// for (`confirm`) opens its sheet over the tab instead of the toast, when it passes the phone's rules (R1–R4,
    /// `ConfirmCenter.openAnswered`) against `context`, what waited before the tap; without a context, or for one
    /// that does not pass, the toast shows and the banner offers it.
    func apply(_ result: TabActionResult, context: ConfirmCenter.AnswerContext? = nil) async {
        if keepAnswer(result) { await load(force: true) }
        await announce(result, context: context)
    }

    /// The answer's document, at once (in the caller's turn, so a page commits with it): true when it carried none
    /// and the tab must be read. Any action may change any page of the module: each is read again before a tap
    /// trusts it.
    @discardableResult
    func keepAnswer(_ result: TabActionResult) -> Bool {
        pages.markStale()
        guard let fresh = result.document else { return true }
        keep(fresh, rev: result.documentRev)
        loadError = nil
        loadedAt = Date()
        return false
    }

    /// The rest of an answer: its confirmation in place, its live session's viewer, or its toast.
    func announce(_ result: TabActionResult, context: ConfirmCenter.AnswerContext?) async {
        if let id = result.confirm, let context, hub.document?.confirm == true, let confirms = app?.push.confirms,
           await confirms.openAnswered(id, context: context, on: hub) {
            return
        }
        // A live session the action just made: its viewer instead of the toast (UI0 §1.2). A hub that does not serve
        // it sends none; should it, `openLive` keeps the tab.
        if let live = result.live, let app {
            await app.openLive(module: moduleID, session: live, moduleName: label)
            return
        }
        if let toast = result.toast { app?.showToast(verbatim: toast) }
    }

    /// What waits for this module before a tap (a row's page's action uses it too).
    func confirmContext() -> ConfirmCenter.AnswerContext? { app?.push.confirms.answerContext(module: moduleID) }

    // MARK: Export

    /// An export action: a document's opens the checklist and reads the list; a row's or a page's moves its own
    /// login at once (`ids: [row]`).
    func startExport(_ export: String, title: String, opener: TabActionRequest) {
        guard !isExporting, exportList == nil, let run = exportRun() else { return }
        if opener.row.isEmpty {
            let list = ExportChecklistModel(title: title, opener: opener, export: export)
            exportList = list
            Task { await load(list, run: run) }
        } else {
            Task { await move([opener.row], opener: opener, export: export, run: run) }
        }
    }

    /// The checklist's move button.
    func moveTicked(_ ids: [String]) async {
        guard let list = exportList, list.phase == .ready, !ids.isEmpty, let run = exportRun() else { return }
        list.setMoving(true)
        let ended = await move(ids, opener: list.opener, export: list.export, run: run)
        if ended {
            exportList = nil
        } else {
            list.setMoving(false)
        }
    }

    /// The checklist's sheet closed: a notice that waited for it shows now.
    func exportSheetClosed() {
        exportList = nil
        if let notice = noticeAfterSheet {
            noticeAfterSheet = nil
            present(notice)
        }
    }

    private func exportRun() -> ExportRun? {
        guard let confirms = app?.push.confirms else { return nil }
        return ExportRun(moduleID: moduleID, language: language, hub: hub, confirms: confirms, exporter: exporter)
    }

    private func load(_ list: ExportChecklistModel, run: ExportRun) async {
        do {
            let answer = try await run.list(list.opener, export: list.export)
            guard exportList === list else { return }
            list.loaded(answer)
        } catch is CancellationError {
            if exportList === list { exportList = nil }
        } catch {
            guard exportList === list else { return }
            noticeAfterSheet = Self.notice(for: error)
            exportList = nil
        }
    }

    /// Moves `ids`; true when the export ended (moved, nothing to move, or an error the person reads), false when it
    /// was cancelled (Face ID or the system's sheet) and the checklist stays.
    private func move(_ ids: [String], opener: TabActionRequest, export: String, run: ExportRun) async -> Bool {
        guard !isExporting else { return false }
        isExporting = true
        defer { isExporting = false }
        let notice: ExportNotice
        do {
            notice = try await run.move(ids, opener: opener, export: export).notice
        } catch is CancellationError {
            return false
        } catch {
            notice = Self.notice(for: error)
        }
        if exportList != nil {
            noticeAfterSheet = notice
        } else {
            present(notice)
        }
        return true
    }

    private func present(_ notice: ExportNotice) {
        if notice.message == nil {
            app?.showToast(verbatim: notice.title)
        } else {
            exportNotice = notice
        }
    }

    private static func notice(for error: any Error) -> ExportNotice {
        let message = switch error as? ExportProblem {
        case .noKeys: String(localized: L.Export.noKeys)
        case .failed: String(localized: L.Export.failed)
        case nil: ErrorWords.text(for: error)
        }
        return ExportNotice(title: String(localized: L.errorTitle), message: message)
    }

    // MARK: Forms

    /// Opens a form of the module in a sheet, for the action that names it.
    func open(_ form: String, title: String, opener: TabActionRequest) {
        openForm = makeForm(form, title: title, opener: opener)
    }

    /// A form of the module for the action that names it, not shown yet (a row's page shows its own).
    func makeForm(_ form: String, title: String, opener: TabActionRequest) -> ModuleFormModel {
        ModuleFormModel(moduleID: moduleID, formID: form, opener: opener, actionTitle: title, hub: hub,
                        confirms: app?.push.confirms, language: language)
    }

    /// A form's sheet ended with `outcome`: the module's answer is shown as an action's; a module, tab or form gone
    /// meanwhile shows the hub's words and reads the tab again.
    func finish(_ outcome: ModuleFormModel.Outcome) async {
        switch outcome {
        case .done(let result):
            let context = openForm?.answerContext
            openForm = nil
            await apply(result, context: context)
        case .gone(let error):
            openForm = nil
            self.error = error
            await load(force: true)
        case .stays:
            break
        }
    }

    // MARK: Links

    /// A row with a link was tapped: its host is shown, and the person decides (R9).
    func tap(_ row: TabScreen.Row) {
        guard let url = row.url else { return }
        open(url)
    }

    /// A link of the tab (R9): the module's own public sub-path on this hub opens at once, any other shows its host
    /// first. It opens in Safari or the app that claims it (`URLOpener`); the demo explains it instead.
    func open(_ url: URL) {
        if TabLinks.opensAtOnce(url, origin: hub.origin, module: moduleID) {
            show(url)
        } else if let host = LinkHost.ascii(url) {
            linking = PendingLink(host: host, url: url)
        }
    }

    /// «Open» of the host's question, or a link that needs none.
    func show(_ url: URL) {
        linking = nil
        if let app, app.isDemo {
            app.explainDemo(L.Demo.cantOpenLink)
            return
        }
        Task { [opener] in await opener.open(url) }
    }
}

extension AppModel {
    /// A short confirmation in the capsule with a module's own words (shown as they are).
    func showToast(verbatim text: String, symbol: String = "checkmark.circle.fill", haptic: SensoryFeedback? = .success) {
        toast = Toast(text: text, symbol: symbol, haptic: haptic)
    }
}
