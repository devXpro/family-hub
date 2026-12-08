import Foundation

/// DEBUG launch argument `-familyScreen <name>` for screenshots and UI checks of the Family tab (used with
/// `-fakeHub <scenario> -screen family`). Release builds ignore it.
///
/// Pushed pages: `passkeys`, `sessions`, `appearance`, `audit`, `delete`, `hub`. Sheets and states on them:
/// `invite`, `invite-link`, `person`, `recovery`, `recovery-link`, `recovery-live`, `passkey`, `device-link`,
/// `device-link-expired`, `audit-entry`, `session-signout`, `delete-typed`, `delete-error`, `notice`.
enum FamilyDebug {
    /// The screen asked for, or nil.
    static var screen: String? {
        #if DEBUG
        UserDefaults.standard.string(forKey: "familyScreen")
        #else
        nil
        #endif
    }

    static func has(_ name: String) -> Bool { screen == name }

    /// The pages pushed at launch.
    static var path: [FamilyRoute] {
        switch screen {
        case "passkeys", "passkey", "device-link", "device-link-expired": [.passkeys]
        case "sessions", "session-signout": [.sessions]
        case "appearance": [.appearance]
        case "audit", "audit-entry": [.audit]
        case "delete", "delete-typed", "delete-error": [.delete]
        case "hub": [.hub]
        default: []
        }
    }

    /// The sheet of F1 opened at launch.
    enum Sheet { case invite }

    static var sheet: Sheet? {
        switch screen {
        case "invite", "invite-link": .invite
        default: nil
        }
    }
}
