import AuthenticationServices
import Foundation
import HubKit
import UIKit

// The system's Credential Exchange (iOS 26, AuthenticationServices): `ASCredentialExportManager.requestExport(for:)`
// shows the system's sheet, where the person reads what an export means and picks the app that takes the logins
// (1Password, Bitwarden, Passwords…); `exportCredentials(_:)` then hands them over through the system, which writes
// nothing to disk. Apple requires the exporting app to have a credential provider extension that declares
// `SupportsCredentialExchange` (the target FamilyHubCredentials): its bundle id is named here.

/// Hands mapped logins to another app. The live one is the system's; tests use their own.
@MainActor
protocol CredentialExporter {
    /// Asks the system for the destination, then hands over `credentials` as one account named `account`. Throws
    /// `CancellationError` when the person closed the system's sheet.
    func export(_ credentials: [ExportCredential], account: String) async throws
}

/// The system's Credential Exchange, anchored on the app's key window.
struct SystemCredentialExporter: CredentialExporter {
    /// The extension's bundle id: the app's own with `.credentials` (project.yml).
    static var extensionID: String? { Bundle.main.bundleIdentifier.map { $0 + ".credentials" } }

    func export(_ credentials: [ExportCredential], account: String) async throws {
        guard let window = Self.keyWindow() else { throw ExportProblem.failed }
        let manager = ASCredentialExportManager(presentationAnchor: window)
        let options: ASCredentialExportManager.ExportOptions
        do {
            options = try await manager.requestExport(for: Self.extensionID)
        } catch {
            throw Self.cancelled(error) ? CancellationError() : error
        }
        let now = Date()
        let data = ASExportedCredentialData(
            accounts: [Self.account(credentials, name: account, now: now)], formatVersion: options.formatVersion,
            exporterRelyingPartyIdentifier: Bundle.main.bundleIdentifier ?? "", exporterDisplayName: "Family Hub",
            timestamp: now)
        do {
            try await manager.exportCredentials(data)
        } catch {
            throw Self.cancelled(error) ? CancellationError() : error
        }
    }

    /// The logins as one exported account: each an item titled with its title, scoped to its addresses, with a
    /// username and password credential and its note.
    static func account(_ credentials: [ExportCredential], name: String, now: Date) -> ASImportableAccount {
        let items = credentials.map { c in
            var held: [ASImportableCredential] = [
                .basicAuthentication(.init(
                    userName: c.username.isEmpty ? nil : field(.string, c.username),
                    password: field(.concealedString, c.password))),
            ]
            if let note = c.note { held.append(.note(.init(content: field(.string, note)))) }
            return ASImportableItem(id: randomID(), created: now, lastModified: now, title: c.title,
                                    scope: ASImportableCredentialScope(urls: c.urls), credentials: held)
        }
        return ASImportableAccount(id: randomID(), userName: name, email: "", collections: [], items: items)
    }

    private static func field(_ type: ASImportableEditableField.FieldType, _ value: String) -> ASImportableEditableField {
        ASImportableEditableField(id: nil, fieldType: type, value: value)
    }

    /// A fresh 16-byte id (the exchange format's ids are opaque).
    private static func randomID() -> Data { withUnsafeBytes(of: UUID().uuid) { Data($0) } }

    /// The person closed the system's sheet.
    private static func cancelled(_ error: any Error) -> Bool {
        if error is CancellationError { return true }
        if let error = error as? ASAuthorizationError, error.code == .canceled { return true }
        return false
    }

    private static func keyWindow() -> UIWindow? {
        UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows).first(where: \.isKeyWindow)
    }
}

/// Why an export stopped before any login moved.
enum ExportProblem: Error, Equatable {
    /// This iPhone has no confirmation keys for the hub.
    case noKeys
    /// The system's export failed.
    case failed
}
