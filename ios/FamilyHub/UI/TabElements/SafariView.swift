import SafariServices
import SwiftUI

/// A link of a tab opened inside the app (UI0 R9): `SFSafariViewController`, which shares nothing with the app.
struct SafariView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        let controller = SFSafariViewController(url: url)
        controller.dismissButtonStyle = .close
        return controller
    }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

/// A link waiting to be shown in `SafariView`.
struct OpenedLink: Identifiable, Equatable {
    let id = UUID()
    let url: URL
}
