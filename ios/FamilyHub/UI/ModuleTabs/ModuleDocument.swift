import Foundation
import HubKit
import Observation
import SwiftUI

/// One module's tab as the app knows it: the document the module wrote for this person, its rows' pages read ahead and
/// the shapes of its screens. There is one per module (`ActiveHub.document(of:)`): the module's tab and its screen opened
/// from Services draw the same one, and the hub reads it ahead, so that the tab is whole when it is opened.
@Observable
@MainActor
final class ModuleDocument {
    let moduleID: String
    let language: String
    private weak var hub: ActiveHub?

    /// The last document the module wrote; nil before the first answer, and after the hub's error state.
    private(set) var document: TabDocument?
    /// The first read failed, or the hub says the module cannot show its tab now (`502 upstream`, ...).
    private(set) var loadError: (any Error)?
    /// The hub answered in this run: what is shown is not only the snapshot's.
    private(set) var isConfirmed = false

    /// The rows' pages in memory, with their revs: a tap opens a page that is already here.
    @ObservationIgnored let pages: PageStore
    /// The tab's last shape: its still bars are drawn in it. It outlives the document.
    @ObservationIgnored private(set) var shape: TabDocument
    /// The last shape of a page seen in each section: a cold page's still bars.
    @ObservationIgnored private var pageShapes: [String: TabPage]
    /// The last shape of each form, by its id (in memory only).
    @ObservationIgnored var formShapes: [String: FormShape] = [:]
    /// The screens in front of the person that draw it whole, themselves or under one of their pages: the module's tab,
    /// its screen in Services.
    @ObservationIgnored private let viewers = NSHashTable<ModuleTabModel>.weakObjects()
    /// The rev of `document` as the hub gave it (memory only): an unchanged tab answers 304.
    @ObservationIgnored private var rev: String?
    /// The rows with a page on screen now, and the batch read that waits for them.
    @ObservationIgnored private var shownPageRows: Set<PageStore.Key> = []
    @ObservationIgnored private var warmTask: Task<Void, Never>?
    /// When the last answer was asked for.
    @ObservationIgnored private var asOf: ContinuousClock.Instant?
    /// When the read began that a tab with nothing to draw waits for; nil when none does.
    var waitingSince: ContinuousClock.Instant? { document == nil && running != nil ? runningSince : nil }
    @ObservationIgnored private var runningSince: ContinuousClock.Instant?
    /// The read on its way; everybody who needs one waits for it. `asks`: it may ask the person to sign in again.
    @ObservationIgnored private var running: (task: Task<Void, Never>, asks: Bool)?
    /// A forced read was asked for while one was running: it runs once more when that one ends, so that a read begun
    /// before a confirmation or a form closed never leaves its older answer as the last word.
    @ObservationIgnored private var rereads = false

    init(moduleID: String, language: String = AppLanguage.tag, hub: ActiveHub) {
        self.moduleID = moduleID
        self.language = language
        self.hub = hub
        // The document of the hub's snapshot first, read again by `read`.
        document = hub.snapshot?.tab(moduleID, language: language)
        shape = hub.snapshot?.tabShape(moduleID) ?? .anyShape
        pageShapes = hub.snapshot?.pageShapes?[moduleID] ?? [:]
        pages = PageStore(reader: PageStore.Reader(single: { [weak hub, moduleID, language] key, rev in
            guard let hub else { throw CancellationError() }
            return try await hub.call {
                try await $0.tabPage(moduleID: moduleID, language: language, section: key.section, row: key.row, rev: rev)
            }
        }, batch: { [weak hub, moduleID, language] rows in
            // Asked at read time: the discovery verdict may come after the document is made.
            guard let hub, hub.document?.tabPagesBatch == true else {
                throw HubError(code: .notFound, message: "no batch pages")
            }
            return try await hub.call(asks: false) {
                try await $0.tabPages(moduleID: moduleID, language: language, rows: rows)
            }
        }))
    }

    // MARK: Reading

    /// Reads the document, unless the last read is under `maxAge` old. A read on its way is waited for; with `force` one
    /// more follows it. It goes on when the caller is cancelled (the person left the tab).
    ///
    /// - Parameter asks: a session that ended may ask the person to sign in again; off for a read ahead.
    func read(force: Bool = false, maxAge: Duration = .seconds(10), asks: Bool = true) async {
        if let running {
            if force { rereads = true }
            await running.task.value
            // A read ahead asks nobody: it was dropped if the session ended, and the tab that is opened asks.
            if asks, !running.asks, !isConfirmed, loadError == nil { await read(asks: true) }
            return
        }
        if !force, document != nil, let asOf, asOf.duration(to: .now) < maxAge { return }
        let task = Task {
            repeat {
                rereads = false
                await fetch(asks: asks)
            } while rereads
            running = nil
        }
        running = (task, asks)
        runningSince = .now
        await task.value
    }

    /// Writes the document into a snapshot that began after it was read.
    func keepAgain() {
        guard let document else { return }
        hub?.keep { [moduleID, language] in $0.setTab(moduleID, language: language, document) }
    }

    /// The next `read` asks again whatever the age of the last one (a confirmation closed meanwhile).
    func invalidate() {
        asOf = nil
        pages.markStale()
    }

    private func fetch(asks: Bool) async {
        guard let hub else { return }
        let asked = ContinuousClock.now
        do {
            let held = document == nil ? nil : rev
            let answer = try await hub.call(asks: asks) { [moduleID, language] in
                try await $0.tab(moduleID: moduleID, language: language, rev: held)
            }
            asOf = asked
            switch answer {
            case .fresh(let fresh, let rev): keep(fresh, rev: rev)
            // The document on show is the module's answer now: nothing is drawn again.
            case .same: warmShownRows()
            }
            confirm()
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            // The connection banner says it; what is on screen stays.
            if document == nil { loadError = error }
        } catch let error as HubError where error.code == .moduleOff || error.code == .notFound {
            // The module went away or was switched off: its document is forgotten, and the tab bar reads the account
            // again and drops the tab.
            fail(error)
            hub.keep { [moduleID] in $0.forgetTabs(moduleID) }
            await hub.refreshBadges()
        } catch {
            // The hub's error state, never a half-drawn tab: the module may refuse this person now (only it knows), so
            // nothing of the document stays, on screen or on disk.
            fail(error)
            hub.keep { [moduleID, language] in $0.setTab(moduleID, language: language, nil) }
        }
    }

    private func fail(_ error: any Error) {
        document = nil
        pages.clear()
        loadError = error
    }

    private func confirm() {
        if loadError != nil { loadError = nil }
        if !isConfirmed { isConfirmed = true }
    }

    /// Shows a document the module wrote, only when it changed: the first one as it is, the answer to what the person did
    /// (`isAnswer`) as one calm move, a newer one that came by itself as one picture that fades into it (when a person
    /// would see the difference). Keeps it in the hub's snapshot.
    private func keep(_ fresh: TabDocument, rev: String?, isAnswer: Bool = false) {
        self.rev = rev
        if fresh != document {
            if isAnswer {
                withAnimation(.calmChange) { document = fresh }
            } else if viewers.allObjects.isEmpty || document?.looksLike(fresh) != false {
                document = fresh
            } else {
                Dissolve.run { document = fresh }
            }
        }
        shape = fresh.shape
        hub?.keep { [moduleID, language] in $0.setTab(moduleID, language: language, fresh) }
        warmShownRows()
    }

    /// The document an action's or a form's answer carried, at once (in the caller's turn, so a page commits with it):
    /// true when it carried none and the tab must be read. Any action may change any page of the module: each is read
    /// again before a tap trusts it.
    func keepAnswer(_ result: TabActionResult) -> Bool {
        pages.markStale()
        guard let fresh = result.document else { return true }
        keep(fresh, rev: result.documentRev, isAnswer: true)
        asOf = .now
        confirm()
        return false
    }

    /// A screen with this document came in front of the person, whole, or went.
    func shows(_ screen: ModuleTabModel, _ on: Bool) {
        if on { viewers.add(screen) } else { viewers.remove(screen) }
    }

    // MARK: Pages

    /// A row with a page came on screen, or went: the pages of the rows on screen are read ahead in one batch.
    func rowShown(_ key: PageStore.Key, _ shown: Bool) {
        if shown {
            shownPageRows.insert(key)
            warmShownRows()
        } else {
            shownPageRows.remove(key)
        }
    }

    /// Reads the missing, old or changed pages of the rows on screen, after the cells settle (one batch for a screen).
    private func warmShownRows() {
        guard warmTask == nil, hub?.document?.tabPagesBatch == true else { return }
        warmTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(60))
            guard let self, !Task.isCancelled else { return }
            warmTask = nil
            pages.prefetch(shownPageRows.compactMap { key in fingerprint(key).map { (key, $0) } })
        }
    }

    /// The row as the document has it, hashed: a page read for another version of the row is read again.
    func fingerprint(_ key: PageStore.Key) -> Int? {
        document?.sections.first { $0.id == key.section }?.rows.first { $0.id == key.row }?.hashValue
    }

    /// The still bars of a page of `section`.
    func pageShape(_ section: String) -> TabPage { pageShapes[section] ?? .anyShape }

    /// A page was shown: the next cold one of its section has its shape.
    func remember(_ page: TabPage, section: String) {
        let shape = page.shape
        guard pageShapes[section] != shape else { return }
        pageShapes[section] = shape
        hub?.keep { [moduleID] in $0.setPageShape(moduleID, section: section, shape) }
    }
}
