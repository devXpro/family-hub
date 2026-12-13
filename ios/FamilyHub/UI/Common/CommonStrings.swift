import Foundation
import HubKit

/// The app's words. Keys are the web's i18n keys where the text is the same (`login.button`), `ios.*` for the app's
/// own (IA §9.1); each has its English default and a comment for the translator, and `Localizable.xcstrings` holds the
/// other languages. Each area adds its own extension (`OnboardingStrings.swift`, ...).
enum L {}

// MARK: Common words

extension L {
    static var appName: LocalizedStringResource {
        .init("app.name", defaultValue: "Family Hub",
              comment: "The app's and the product's name, a title on the welcome and sign-in screens. A brand: keep it in Latin letters.")
    }

    static var ok: LocalizedStringResource {
        .init("common.ok", defaultValue: "OK", comment: "The button that closes an alert. Very short.")
    }

    static var cancel: LocalizedStringResource {
        .init("common.cancel", defaultValue: "Cancel", comment: "Button: closes a dialog or a sheet without doing anything. Short.")
    }

    static var close: LocalizedStringResource {
        .init("common.close", defaultValue: "Close", comment: "Button: closes a screen or a flow. Short.")
    }

    static var next: LocalizedStringResource {
        .init("common.next", defaultValue: "Next", comment: "Button: goes to the next step of a flow. Short.")
    }

    static var back: LocalizedStringResource {
        .init("ios.back", defaultValue: "Back", comment: "VoiceOver: the back chevron of a joining flow's step.")
    }

    static var copy: LocalizedStringResource {
        .init("common.copy", defaultValue: "Copy", comment: "Context menu item: copies a value (the hub's address). Short.")
    }

    static var copied: LocalizedStringResource {
        .init("common.copied", defaultValue: "Copied",
              comment: "A short confirmation in a capsule after something was copied to the clipboard.")
    }

    static var retry: LocalizedStringResource {
        .init("offline.retry", defaultValue: "Retry",
              comment: "Button under an error or the hub-offline screen: tries again. Short.")
    }
}

// MARK: Errors (IA §8.1)

extension L {
    static var errorTitle: LocalizedStringResource {
        .init("error.title", defaultValue: "That didn't work", comment: "The title of an error alert. Short.")
    }

    static var errorGeneric: LocalizedStringResource {
        .init("error.generic", defaultValue: "Something went wrong. Try again.",
              comment: "An error alert's text when nothing more specific is known.")
    }

    static var sessionExpired: LocalizedStringResource {
        .init("session.expired", defaultValue: "Session expired — please sign in again",
              comment: "A capsule over the sign-in screen when the session ended and signing in again was cancelled or failed.")
    }

    static var loading: LocalizedStringResource {
        .init("ios.loading", defaultValue: "Loading",
              comment: "VoiceOver: what the placeholder rows of a list that is loading say.")
    }

    static var noAccessTitle: LocalizedStringResource {
        .init("noaccess.title", defaultValue: "No access",
              comment: "Title of a screen the person has no access to (the administrator's section reached by someone else). Short.")
    }

    static var noAccessText: LocalizedStringResource {
        .init("noaccess.text", defaultValue: "This section is for the hub's administrator only.",
              comment: "Text under the no-access title.")
    }

    static var goHome: LocalizedStringResource {
        .init("common.home", defaultValue: "Go home",
              comment: "Button under a no-access or gone screen: back to the services list. Short.")
    }

    static var offlineTitle: LocalizedStringResource {
        .init("offline.title", defaultValue: "The hub is offline",
              comment: "Title of the full screen shown when the hub does not answer (the internet is there).")
    }

    static var offlineText: LocalizedStringResource {
        .init("offline.text", defaultValue: "The server may be restarting, or the internet is down. Trying to reconnect.",
              comment: "Text of the hub-offline screen, under its title.")
    }

    static var deviceOfflineTitle: LocalizedStringResource {
        .init("ios.offline.device.title", defaultValue: "No internet connection",
              comment: "Title of the full screen shown when the iPhone itself has no network.")
    }

    /// The words of a hub's error code, as the web words it (`HubErrorText`'s keys). Written out one by one so the
    /// catalogue knows every key.
    static func error(_ code: HubErrorCode) -> LocalizedStringResource {
        switch code {
        case .accessEnded:
            .init("error.access_ended", defaultValue: "Your access has ended. Ask the owner to extend it.",
                  comment: "Error text: the person's access term is over.")
        case .conflict:
            .init("error.conflict", defaultValue: "That already exists.", comment: "Error text: the thing already exists.")
        case .forbidden:
            .init("error.forbidden", defaultValue: "You don't have permission to do this.",
                  comment: "Error text: the person's role does not allow the action.")
        case .internal:
            .init("error.internal", defaultValue: "Something broke on the hub. Try later.",
                  comment: "Error text: the hub's server failed.")
        case .invalid:
            .init("error.invalid", defaultValue: "Check what you entered.", comment: "Error text: a field is wrong.")
        case .invalidPermission:
            .init("error.invalid_permission", defaultValue: "That is no longer offered — reload the page.",
                  comment: "Error text: a permission that no longer exists was chosen.")
        case .lastOwner:
            .init("error.last_owner", defaultValue: "You're the family's last owner. Delete the family instead.",
                  comment: "Error text: the last owner of a family can't delete their own account; the family must be deleted instead.")
        case .superadmin:
            .init("error.superadmin", defaultValue: "The hub administrator's account can't be deleted here.",
                  comment: "Error text: the hub's administrator can't delete their own account here.")
        case .moduleOff:
            .init("error.module_off", defaultValue: "This service is switched off: you can't sign in to it now.",
                  comment: "Error text: the family switched the service off.")
        case .noSession:
            .init("error.no_session", defaultValue: "Session expired — please sign in again",
                  comment: "Error text: the session ended.")
        case .notFound:
            .init("error.not_found", defaultValue: "This no longer exists.", comment: "Error text: the thing is gone.")
        case .rateLimited:
            .init("error.rate_limited", defaultValue: "Too many tries. Wait a minute.",
                  comment: "Error text: too many requests; the person waits a minute.")
        case .stepUpRequired:
            .init("error.step_up_required", defaultValue: "Please confirm it's you.",
                  comment: "Error text: the action needs Face ID first.")
        case .upstream:
            .init("error.upstream", defaultValue: "The service didn't answer. Try later.",
                  comment: "Error text: a module of the hub failed.")
        case .recoveryRefused:
            .init("error.recovery_refused",
                  defaultValue: "This person's access can't be restored from here. Yours and the hub administrator's can't be restored this way, and a closed access must be extended first.",
                  comment: "Error text: the recovery chain does not allow restoring this person's access.")
        case .unreachable:
            .init("error.offline", defaultValue: "The hub can't be reached right now. Check your internet.",
                  comment: "Error text: the hub did not answer.")
        case .offline:
            .init("ios.offline.device.text", defaultValue: "Connect to Wi-Fi or mobile data. The app reconnects by itself.",
                  comment: "Text of the no-internet screen and of an error when the iPhone has no network.")
        case .attestationInvalid:
            attestUnsupported
        default:
            errorGeneric
        }
    }
}

// MARK: Step-up (IA §1.4, G7)

extension L {
    /// The reason shown with Face ID before a sensitive action: `action` is one of the `stepup.action.*` words.
    static func stepUpReason(_ action: String) -> LocalizedStringResource {
        .init("stepup.text", defaultValue: "To \(action), confirm with Face ID or Touch ID.",
              comment: "The reason shown with Face ID before a sensitive action. The placeholder is the action in lowercase, e.g. \"invite someone\".")
    }

    static var stepUpTitle: LocalizedStringResource {
        .init("stepup.title", defaultValue: "Confirm it's you",
              comment: "The reason shown with Face ID before a sensitive action whose words are not known.")
    }

    static var stepUpFailed: LocalizedStringResource {
        .init("stepup.failed", defaultValue: "Couldn't confirm. Try again.",
              comment: "Alert text: confirming with Face ID failed (not cancelled).")
    }

    static var noKey: LocalizedStringResource {
        .init("ios.login.no_key",
              defaultValue: "This iPhone has no key for this hub. On the hub's website open Family → Passkeys → Connect a device, and scan the code.",
              comment: "The app holds no sign-in key for this hub (it was removed on the website). Names the website's menu path; keep it close to the web's words for Family, Passkeys and Connect a device.")
    }
}

extension HubError {
    /// This error's words for the screen, in the app's language.
    var localizedText: String {
        String(localized: L.error(code))
    }
}
