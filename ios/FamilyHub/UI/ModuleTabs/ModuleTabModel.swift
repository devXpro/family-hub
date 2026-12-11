import Foundation
import HubKit
import Observation
import SwiftUI

/// One module tab's data: the document the module wrote for this person, its reads and its actions, with the rules of
/// the web (CONTRACT.md "Tabs"): read on open, on pull, when the app returns and every `refresh_after` seconds while
/// visible; an action asks its `confirm` first, then the module answers with the document as it is now and perhaps a
/// toast, or refuses it with a sentence the person reads.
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

    private var loadedAt: Date?
    private var isLoading = false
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
    }

    /// A read again failed while the tab showed its document: said once, until a read succeeds.
    private var toldRevalidation = false

    /// What the screen draws; nil while there is no document.
    var screen: TabScreen? { document.map { TabScreen($0, label: label) } }

    /// Seconds until the next read while the tab is on screen; 0: none.
    var refreshAfter: Int { document?.refreshAfter ?? 0 }

    // MARK: Reading

    /// Reads the document, unless the last read is under 10 s old (the app's rule, IA §1.3) and `force` is off.
    func load(force: Bool = false) async {
        if !force, document != nil, let loadedAt, Date().timeIntervalSince(loadedAt) < 10 { return }
        guard !isLoading else { return }
        isLoading = true
        defer { isLoading = false }
        do {
            let fresh = try await hub.call { [moduleID, language] in
                try await $0.tab(moduleID: moduleID, language: language)
            }
            keep(fresh)
            loadError = nil
            loadedAt = Date()
            toldRevalidation = false
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            // The connection banner says it; what is on screen stays.
            if document == nil { loadError = error }
        } catch let error as HubError where error.code == .moduleOff || error.code == .notFound {
            // The module went away or was switched off: its document is forgotten, and the tab bar reads the account
            // again and drops the tab.
            document = nil
            loadError = error
            hub.keep { [moduleID] in $0.forgetTabs(moduleID) }
            await hub.refreshBadges()
        } catch {
            if document == nil {
                // The hub's error state, never a half-drawn tab.
                loadError = error
            } else if !toldRevalidation {
                // The document on screen stays; the actions' alert says it once.
                toldRevalidation = true
                self.error = error
            }
        }
    }

    /// Shows a document the module wrote (only when it changed) and keeps it in the hub's snapshot.
    private func keep(_ fresh: TabDocument) {
        if fresh != document { document = fresh }
        hub.keep { [moduleID, language] in $0.setTab(moduleID, language: language, fresh) }
    }

    // MARK: Actions

    /// The person chose an action of a row (a swipe or the menu): the question first when it has one.
    func choose(_ action: TabScreen.Action, on row: TabScreen.Row) {
        if action.confirm != nil {
            confirming = PendingAction(row: row, action: action)
        } else {
            Task { await perform(action, on: row) }
        }
    }

    /// «Yes» of the confirmation.
    func confirmPending() async {
        guard let pending = confirming else { return }
        confirming = nil
        await perform(pending.action, on: pending.row)
    }

    /// Sends the action. The module's answer replaces the document (or the tab is read again when it sends none), and
    /// its toast is shown in the app's capsule. A refusal (422) shows the module's sentence; the tab is then read again
    /// as the row may be gone.
    func perform(_ action: TabScreen.Action, on row: TabScreen.Row) async {
        guard !isActing else { return }
        isActing = true
        defer { isActing = false }
        let request = TabActionRequest(section: row.section, row: row.id, action: action.id)
        do {
            let result = try await hub.call { [moduleID, language] in
                try await $0.tabAction(moduleID: moduleID, language: language, request)
            }
            if let fresh = result.document {
                keep(fresh)
                loadError = nil
                loadedAt = Date()
            } else {
                await load(force: true)
            }
            if let toast = result.toast { app?.showToast(verbatim: toast) }
        } catch is CancellationError {
        } catch let error as HubError where error.code == .actionRefused {
            self.error = error
            await load(force: true)
        } catch {
            self.error = error
        }
    }

    // MARK: Links

    /// A row with a link was tapped: its host is shown, and the person decides.
    func tap(_ row: TabScreen.Row) {
        guard let url = row.url, let host = row.host else { return }
        linking = PendingLink(host: host, url: url)
    }
}

extension AppModel {
    /// A short confirmation in the capsule with a module's own words (shown as they are).
    func showToast(verbatim text: String, symbol: String = "checkmark.circle.fill", haptic: SensoryFeedback? = .success) {
        toast = Toast(text: text, symbol: symbol, haptic: haptic)
    }
}
