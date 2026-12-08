import SwiftUI
import UIKit

/// Alerts and questions the app raises by itself (a failed step-up, the recovery notice, "continue with this link?"),
/// shown over whatever is on screen, a sheet or a full-screen flow included: SwiftUI's `.alert` shows only where it is
/// attached, so these go through UIKit on the topmost view controller. Errors of a screen's own action stay on that
/// screen (`errorAlert`).
@MainActor
protocol Presenter {
    /// An alert with one button (`OK` unless `button` says otherwise); returns when it is closed.
    func alert(title: String, message: String?, button: String?) async
    /// A question with a cancel button and one action; true when the action was chosen.
    func confirm(title: String, message: String?, action: String, destructive: Bool) async -> Bool
    /// A choice among options (an action sheet); the index chosen, nil when cancelled.
    func choose(title: String?, options: [String]) async -> Int?
    /// The recovery notice (O10): `message` under `title`, and the person's own assistant connections with «Отключить
    /// все» when there are any (they survive a recovery). Returns when the person closes it. Without connections it is
    /// the plain alert.
    func recoveryNotice(title: String, message: String, button: String, connections: [NoticeConnection],
                        disconnectAll: @escaping @MainActor () async throws -> Void) async
}

extension Presenter {
    /// A presenter that cannot list connections shows the words alone.
    func recoveryNotice(title: String, message: String, button: String, connections: [NoticeConnection],
                        disconnectAll: @escaping @MainActor () async throws -> Void) async {
        await alert(title: title, message: message, button: button)
    }
}

/// The real presenter: `UIAlertController` on the topmost view controller of the key window.
struct UIKitPresenter: Presenter {
    func alert(title: String, message: String?, button: String?) async {
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            let alert = UIAlertController(title: title, message: message, preferredStyle: .alert)
            alert.addAction(UIAlertAction(title: button ?? String(localized: L.ok), style: .default) { _ in
                done.resume()
            })
            guard present(alert) else { return done.resume() }
            // The alert tells of something that failed (a refused ceremony, a missing key).
            UINotificationFeedbackGenerator().notificationOccurred(.error)
        }
    }

    func confirm(title: String, message: String?, action: String, destructive: Bool) async -> Bool {
        await withCheckedContinuation { (done: CheckedContinuation<Bool, Never>) in
            let alert = UIAlertController(title: title, message: message, preferredStyle: .alert)
            alert.addAction(UIAlertAction(title: String(localized: L.cancel), style: .cancel) { _ in
                done.resume(returning: false)
            })
            alert.addAction(UIAlertAction(title: action, style: destructive ? .destructive : .default) { _ in
                done.resume(returning: true)
            })
            guard present(alert) else { return done.resume(returning: false) }
        }
    }

    func choose(title: String?, options: [String]) async -> Int? {
        await withCheckedContinuation { (done: CheckedContinuation<Int?, Never>) in
            let sheet = UIAlertController(title: title, message: nil, preferredStyle: .actionSheet)
            for (index, option) in options.enumerated() {
                sheet.addAction(UIAlertAction(title: option, style: .default) { _ in done.resume(returning: index) })
            }
            sheet.addAction(UIAlertAction(title: String(localized: L.cancel), style: .cancel) { _ in
                done.resume(returning: nil)
            })
            guard present(sheet) else { return done.resume(returning: nil) }
        }
    }

    func recoveryNotice(title: String, message: String, button: String, connections: [NoticeConnection],
                        disconnectAll: @escaping @MainActor () async throws -> Void) async {
        guard !connections.isEmpty else { return await alert(title: title, message: message, button: button) }
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            final class Host { var controller: UIViewController? }
            let host = Host()
            let sheet = RecoveryNoticeSheet(title: title, message: message, button: button, connections: connections,
                                            disconnectAll: disconnectAll) {
                host.controller?.dismiss(animated: true) { done.resume() }
            }
            let controller = UIHostingController(rootView: sheet)
            controller.isModalInPresentation = true
            controller.sheetPresentationController?.detents = [.large()]
            host.controller = controller
            guard present(controller) else { return done.resume() }
        }
    }

    /// Presents on the topmost view controller; false when there is no window (the unit tests' host app).
    private func present(_ controller: UIViewController) -> Bool {
        let windows = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
        guard var top = (windows.first(where: \.isKeyWindow) ?? windows.first)?.rootViewController else {
            return false
        }
        while let presented = top.presentedViewController, !presented.isBeingDismissed { top = presented }
        top.present(controller, animated: true)
        return true
    }
}

#if DEBUG
/// A presenter for tests: records what was shown and answers as told.
@MainActor
final class RecordingPresenter: Presenter {
    /// The titles of everything shown, in order.
    private(set) var shown: [String] = []
    /// The texts under them (empty for none).
    private(set) var messages: [String] = []
    /// What `confirm` answers.
    var confirms = true
    /// What `choose` answers.
    var choice: Int? = 0

    func alert(title: String, message: String?, button: String?) async {
        shown.append(title)
        messages.append(message ?? "")
    }

    func confirm(title: String, message: String?, action: String, destructive: Bool) async -> Bool {
        shown.append(title)
        messages.append(message ?? "")
        return confirms
    }

    func choose(title: String?, options: [String]) async -> Int? {
        shown.append(title ?? "")
        return choice
    }
}
#endif
