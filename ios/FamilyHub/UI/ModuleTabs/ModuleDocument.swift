import Foundation
import HubKit
import Observation
import SwiftUI

extension HubError {
    /// It says something about the module or the person: the tab shown before is not theirs to see any more. Anything else
    /// (no connection, too many reads, a module that is down or slow) says nothing about it.
    fileprivate var endsTab: Bool {
        switch code {
        case .moduleOff, .notFound, .forbidden, .accessEnded: true
        default: false
        }
    }
}

/// One module's tab as the app knows it: the document the module wrote for this person, its rows' pages read ahead and
/// the shapes of its screens. There is one per module (`ActiveHub.document(of:)`): the module's tab and its screen opened
/// from Services draw the same one, and the hub reads it ahead, so that the tab is whole when it is opened.
@Observable
@MainActor
final class ModuleDocument {
    let moduleID: String
    let language: String
    private weak var hub: ActiveHub?

    /// The last document the module wrote; nil before the first answer, and once the person may not see it.
    private(set) var document: TabDocument?
    /// Why there is no document: the first read failed, or the hub or the document said that there is none any more.
    private(set) var loadError: (any Error)?
    /// Why the last read failed; nil when it did not.
    @ObservationIgnored private(set) var readError: (any Error)?
    /// The hub answered in this run: what is shown is not only the snapshot's.
    private(set) var isConfirmed = false

    /// The rows' pages in memory, with their revs: a tap opens a page that is already here.
    @ObservationIgnored let pages: PageStore
    /// The tab's last shape: its still bars are drawn in it. It outlives a document that cannot be read.
    @ObservationIgnored private(set) var shape: TabDocument
    /// The last shape of a page seen in each section: a cold page's still bars.
    /// Keyed by `HubSnapshot.sectionKey`.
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
            readError = nil
        } catch is CancellationError {
        } catch let error as HubError where error.endsTab {
            // Nothing of it stays, on screen or on disk.
            fail(error)
            shape = .anyShape
            pageShapes = [:]
            formShapes = [:]
            hub.keep { [moduleID] in $0.forgetTabs(moduleID) }
            // A module that went away or was switched off: the tab bar reads the account again and drops the tab.
            if error.code == .moduleOff || error.code == .notFound { await hub.refreshBadges() }
        } catch let error as HubError where error.code == .badAnswer {
            // A document this app cannot read: the hub's error state, never a half-drawn tab, nor one that may be wrong.
            fail(error)
            hub.keep { [moduleID, language] in $0.setTab(moduleID, language: language, nil) }
        } catch {
            // The module may answer the next time: what is there stays. With nothing there the error is the screen; a read
            // ahead leaves that to the tab's own read.
            readError = error
            if document == nil, asks { loadError = error }
        }
    }

    private func fail(_ error: any Error) {
        document = nil
        pages.clear()
        loadError = error
        readError = error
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
    func pageShape(_ section: String) -> TabPage { pageShapes[HubSnapshot.sectionKey(section)] ?? .anyShape }

    /// A page was shown: the next cold one of its section has its shape.
    func remember(_ page: TabPage, section: String) {
        let shape = page.shape
        let key = HubSnapshot.sectionKey(section)
        guard pageShapes[key] != shape else { return }
        pageShapes[key] = shape
        hub?.keep { [moduleID] in $0.setPageShape(moduleID, section: section, shape) }
    }
}
