import Foundation
import HubKit

// The one way into the screen viewer (UI0 §1.2, §2.3): a push with `live`, a tab's `live` action and
// `TabActionResult.live` all call `AppModel.openLive`. The viewer opens only on a hub whose discovery says `live`;
// anywhere else, and for an id that is not a session's, the module's tab opens instead (as an older app does).

extension AppModel {
    /// Opens a live session of a module of the active hub: the native viewer over the app, or the module's tab.
    ///
    /// - Parameters:
    ///   - module: the module whose session it is (the tab's own module; a push's `module`).
    ///   - session: the session id (`l-` and 16 hex digits); any other string opens the module's tab.
    ///   - note: the words that asked for the screen, as the module wrote them: a push's text, or an attention card's
    ///     title with its subtitle as the byline. Nil for a screen the person opened themself.
    ///   - moduleName: the module's name when the caller knows it (a push's `module_name`).
    func openLive(module: String, session: String, note: LiveNote? = nil, moduleName: String? = nil) async {
        guard let hub = active else { return }
        guard LiveWire.isSessionID(session), LiveWire.isModuleID(module) else {
            openModule(module)
            return
        }
        // A push may launch the app: the hub in use first (else its tab, which shows the hub's own state), then its
        // discovery (a snapshot's document is never trusted for it).
        do {
            try await hub.untilReady()
        } catch {
            if active === hub { openModule(module) }
            return
        }
        guard active === hub else { return }
        guard await hub.verifiedDocument()?.live == true else {
            openModule(module)
            return
        }
        live = LiveTarget(origin: hub.origin, module: module, session: session, note: note, moduleName: moduleName)
    }
}
