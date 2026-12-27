import AuthenticationServices
import UIKit

// Family Hub's credential provider extension. Apple lets an app export logins through Credential Exchange
// (`ASCredentialExportManager`, the app's "Move to another app") only when it has one that declares
// `SupportsCredentialExchange` (Info.plist). It holds no logins and reaches nothing: no network, no Keychain group, no
// device keys. Should the person pick Family Hub to fill a password somewhere, it says the logins are used from the app
// itself, and its Close button cancels the request (`ASExtensionError.userCanceled`).
final class CredentialProviderViewController: ASCredentialProviderViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .systemBackground

        let label = UILabel()
        label.text = String(localized: LocalizedStringResource(
            "ios.credentials.open_app", defaultValue: "Open Family Hub to use your logins.", table: "Credentials",
            comment: "The only screen of Family Hub's AutoFill extension (shown if the person picks Family Hub to fill a password in another app): its logins are only used from the Family Hub app itself."))
        label.font = .preferredFont(forTextStyle: .body)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .label
        label.textAlignment = .center
        label.numberOfLines = 0

        var config = UIButton.Configuration.bordered()
        config.title = String(localized: LocalizedStringResource(
            "ios.credentials.close", defaultValue: "Close", table: "Credentials",
            comment: "Button that closes Family Hub's AutoFill screen. Short."))
        let close = UIButton(configuration: config, primaryAction: UIAction { [weak self] _ in self?.cancel() })

        let stack = UIStackView(arrangedSubviews: [label, close])
        stack.axis = .vertical
        stack.spacing = 20
        stack.alignment = .center
        stack.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerYAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerYAnchor),
            stack.leadingAnchor.constraint(equalTo: view.layoutMarginsGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: view.layoutMarginsGuide.trailingAnchor),
        ])
    }

    /// No UI may show here: the request is cancelled at once.
    override func provideCredentialWithoutUserInteraction(for credentialRequest: any ASCredentialRequest) {
        cancel()
    }

    private func cancel() {
        extensionContext.cancelRequest(withError: ASExtensionError(.userCanceled))
    }
}
