import HubKit
import UIKit

// The one way into the screen viewer (UI0 §1.2, §2.3): a push with `live`, a tab's `live` action and
// `TabActionResult.live` all call `AppModel.openLive`. The viewer opens only on a hub whose discovery says `live`;
// anywhere else, and for an id that is not a session's, the module's tab opens instead (as an older app does). The
// words that asked for the screen come from the hub itself once the viewer connects (its `session` message).

extension AppModel {
    /// How long a tap holds the old screen for the viewer's first picture.
    static let liveHold: Duration = .milliseconds(300)

    /// Opens a live session of a module of the active hub: the native viewer over the app, or the module's tab. The line
    /// is opened at once (never before the tap: a new viewer closes the session's old one); the screen under it stays
    /// for its first picture, at most `liveHold`, and `openingLive` says which control waits.
    ///
    /// - Parameters:
    ///   - module: the module whose session it is (the tab's own module; a push's `module`).
    ///   - session: the session id (`l-` and 16 hex digits); any other string opens the module's tab.
    ///   - moduleName: the module's name when the caller knows it (a push's `module_name`).
    ///   - hold: how long the old screen waits (tests make it longer).
    func openLive(module: String, session: String, moduleName: String? = nil, hold: Duration = liveHold) async {
        guard let hub = active else { return }
        guard LiveWire.isSessionID(session), LiveWire.isModuleID(module) else {
            openModule(module)
            return
        }
        let target = LiveTarget(origin: hub.origin, module: module, session: session, moduleName: moduleName)
        // It shows, or opens, already: a second line would close the first.
        guard live?.id != target.id, openingLive?.id != target.id else { return }
        openingLive = target
        defer { if openingLive?.id == target.id { openingLive = nil } }
        let since = ContinuousClock.now
        let links = linkEpoch
        // The session is this person's: nothing of it reaches the one who signs in here meanwhile.
        let shell = hub.shell
        // A push may launch the app: the hub in use first (else its tab, which shows the hub's own state), then its
        // discovery (a snapshot's document is never trusted for it).
        do {
            try await hub.untilReady()
        } catch {
            if active === hub, hub.shell == shell { openModule(module) }
            return
        }
        guard active === hub, hub.shell == shell else { return }
        let serves = await hub.verifiedDocument()?.live == true
        guard active === hub, hub.shell == shell else { return }
        guard serves else {
            openModule(module)
            return
        }
        let viewer = LiveViewerModel(target: target, opener: ActiveHubLiveOpener(hub: hub))
        viewer.hello = Self.hello
        viewer.start()
        await viewer.untilShown(atMost: hold - since.duration(to: .now))
        // Another screen, hub, person or link meanwhile.
        guard active === hub, hub.shell == shell, openingLive?.id == target.id, linkEpoch == links, !viewer.closes else {
            viewer.stop()
            return
        }
        OrientationLock.expectLandscape()
        live = viewer
    }

    /// The viewer's size before it is there: the window's, as it will fill it.
    private static var hello: LiveInput? {
        guard let window = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first
        else { return nil }
        let size = window.bounds.inset(by: window.safeAreaInsets).size
        return .hello(width: Int(size.width), height: Int(size.height), scale: Double(window.traitCollection.displayScale))
    }
}
