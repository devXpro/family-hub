import Foundation
import HubKit

/// DEBUG launch argument `-familyScreen <name>` for screenshots and UI checks of the Family tab (used with
/// `-fakeHub <scenario> -screen family`). Release builds ignore it.
///
/// Pushed pages: `passkeys`, `sessions`, `appearance`, `audit`, `delete`, `hub`, `notify`, `internet` (the tunnel card, `TunnelDebug`). Sheets and states on them:
/// `f1-bottom` (F1 scrolled to its end), `f1-about` (F1 scrolled to About), `invite`, `invite-link`, `person`, `recovery`, `recovery-link`, `recovery-live`, `passkey`, `device-link`,
/// `device-link-expired`, `audit-entry`, `session-signout`, `delete-typed`, `delete-error`, `notice`, `farewell`, `leave`
/// («Delete my account» sheet open) and `leave-typed` (the same, the person's name already typed);
/// `person-live` and `recovery-live` first make a recovery link for the first other person.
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
        case "notify", "notify-remove": [.notify]
        case "internet": [.internet]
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

    /// Before the first read: the state a screenshot needs on the fake hub.
    static func prepare(hub: ActiveHub) async {
        #if DEBUG
        guard has("person-live") || has("recovery-live") else { return }
        if let account = try? await hub.api?.account(), let other = account.members.first(where: { !$0.you }) {
            _ = try? await hub.api?.createMemberRecovery(personID: other.id)
        }
        #endif
    }

    /// Whether a person's sheet opens at launch, and over which person.
    static var opensPerson: Bool {
        ["person", "person-live", "recovery", "recovery-link", "recovery-live"].contains(screen ?? "")
    }
}
