import UIKit

// The app is portrait; only the screen viewer may turn to landscape (the remote page's viewport never changes: the
// picture fits the new area, the zoom local). The app delegate asks `mask` for the windows' orientations.

@MainActor
enum OrientationLock {
    /// The screen viewer is up: landscape is allowed.
    private(set) static var allowsLandscape = false

    /// The orientations the app's windows may take now.
    static var mask: UIInterfaceOrientationMask { allowsLandscape ? [.portrait, .landscape] : .portrait }

    /// The viewer shows (`true`) or closes (`false`): the windows learn the new set, and on close they turn back to
    /// portrait.
    static func allowLandscape(_ allow: Bool) {
        guard allowsLandscape != allow else { return }
        allowsLandscape = allow
        for scene in UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }) {
            for window in scene.windows {
                var controller = window.rootViewController
                while let c = controller {
                    c.setNeedsUpdateOfSupportedInterfaceOrientations()
                    controller = c.presentedViewController
                }
            }
            if !allow { scene.requestGeometryUpdate(.iOS(interfaceOrientations: .portrait)) }
        }
    }
}
