import Foundation
import HubKit

// The one way into a module's live session viewer (UI0 §1.2, §2.3): a tab's `live` action, the attention card's and an
// action's answer (`TabActionResult.live`) all come through `AppModel.openLive`. The native viewer itself is UI-A5's: it
// registers its presenter in `LiveEntry.present` at launch. Until one is registered, and on a hub whose discovery does
// not say `live`, the module's tab is opened instead (where the same actions stay reachable).

@MainActor
enum LiveEntry {
    /// Shows the viewer of a module's live session over the app; set once by the viewer (UI-A5).
    static var present: ((_ app: AppModel, _ module: String, _ session: String) -> Void)?
}

extension AppModel {
    /// Opens a live session of `module` on the active hub: its viewer on a hub that serves it (discovery `live`), else
    /// the module's tab. `session` is checked for its shape only; the viewer's socket checks the rest.
    @MainActor
    func openLive(module: String, session: String, hub: ActiveHub?) {
        guard TabAction.isLiveSession(session), hub?.document?.live == true, let present = LiveEntry.present else {
            openModule(module)
            return
        }
        present(self, module, session)
    }
}
