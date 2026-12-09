import Foundation

// The words of onboarding and sign-in (IA §3, §9.1). Web keys where the web says the same.

// MARK: O1, O2, O2b

extension L {
    static var welcomeText: LocalizedStringResource {
        .init("ios.welcome.text", defaultValue: "Open the invite link someone sent you, or scan the QR code on your hub's page.",
              comment: "Welcome screen (the app's first screen), under the app's name.")
    }

    static var welcomeSignIn: LocalizedStringResource {
        .init("ios.welcome.signin", defaultValue: "I already have an account",
              comment: "Welcome screen, plain button for a person who already uses a hub (e.g. on the web): opens the screen where they type the hub's address.")
    }

    static var welcomeFound: LocalizedStringResource {
        .init("ios.welcome.found", defaultValue: "Your hubs",
              comment: "Welcome screen, section header over the hubs whose sign-in keys this iPhone holds (synced through iCloud).")
    }

    static var welcomeFootnote: LocalizedStringResource {
        .init("ios.welcome.footnote", defaultValue: "Got a link in a message? Just tap it.",
              comment: "Welcome screen, footnote at the bottom.")
    }

    static var scanTitle: LocalizedStringResource {
        .init("ios.scan.title", defaultValue: "Scan QR Code",
              comment: "Welcome screen's main button and the title of the camera sheet that reads a hub's QR code. Title case in English.")
    }

    static var scanHint: LocalizedStringResource {
        .init("ios.scan.hint", defaultValue: "Point the camera at the QR code on the hub's page.",
              comment: "The camera sheet, under the viewfinder.")
    }

    static var scanNotHub: LocalizedStringResource {
        .init("ios.scan.not_hub", defaultValue: "This QR code isn't a Family Hub link.",
              comment: "The camera sheet, a note when the code read is not a hub's link; the camera keeps reading.")
    }

    static var cameraDeniedTitle: LocalizedStringResource {
        .init("ios.scan.camera_denied.title", defaultValue: "No access to the camera",
              comment: "The camera sheet when the camera is not allowed or the device has none: title.")
    }

    static var cameraDeniedText: LocalizedStringResource {
        .init("ios.scan.camera_denied.text",
              defaultValue: "Allow the camera in Settings to scan the code. Or just tap the link if someone sent it to you.",
              comment: "The camera sheet when the camera is not allowed: text under the title.")
    }

    static var openSettings: LocalizedStringResource {
        .init("ios.scan.open_settings", defaultValue: "Open Settings",
              comment: "Button: opens the app's page in the iPhone's Settings (to allow the camera). Short.")
    }

    static var setupTitle: LocalizedStringResource {
        .init("ios.link.setup.title", defaultValue: "Set up the hub in Safari",
              comment: "The camera sheet read a new hub's setup code, which only the website handles: title.")
    }

    static var setupText: LocalizedStringResource {
        .init("ios.link.setup.text",
              defaultValue: "A new hub's first run happens on its website. When you're done, connect this iPhone under Family → Passkeys.",
              comment: "The camera sheet read a setup code: text. Family and Passkeys are the website's menu names.")
    }

    static var openSafari: LocalizedStringResource {
        .init("ios.link.open_safari", defaultValue: "Open in Safari", comment: "Button: opens the link in Safari. Short.")
    }

    static func linkHub(_ hub: String) -> LocalizedStringResource {
        .init("ios.link.hub", defaultValue: "Hub \(hub)",
              comment: "A small line under the titles of the joining and sign-in screens: the hub's address (e.g. https://hub.example.org).")
    }

    static var pasteTitle: LocalizedStringResource {
        .init("ios.paste.title", defaultValue: "Paste the Link", comment: "Title of the screen where a copied hub link is pasted.")
    }

    static var pasteTitleInvite: LocalizedStringResource {
        .init("ios.paste.title.invite", defaultValue: "Paste the Invite",
              comment: "Title of the paste screen when the link is an invite.")
    }

    static var pasteTitleDevice: LocalizedStringResource {
        .init("ios.paste.title.device", defaultValue: "Paste the Sign-In Link",
              comment: "Title of the paste screen when the link connects another device.")
    }

    static var pasteTitleRecovery: LocalizedStringResource {
        .init("ios.paste.title.recovery", defaultValue: "Paste the Recovery Link",
              comment: "Title of the paste screen when the link restores access.")
    }

    static var pasteText: LocalizedStringResource {
        .init("ios.paste.text",
              defaultValue: "Copy the link on the hub's page or from the message it came in, then tap Paste.",
              comment: "The paste screen, under the title. Paste is the system's paste button below.")
    }

    static var pasteNotLink: LocalizedStringResource {
        .init("ios.paste.not_link", defaultValue: "That isn't a Family Hub link. Copy the link on the hub's page again.",
              comment: "A red note after a paste that is not a hub's link.")
    }

    static func pasteOtherHub(_ hub: String) -> LocalizedStringResource {
        .init("ios.paste.other_hub", defaultValue: "That link is for another hub, \(hub).",
              comment: "A red note after pasting a link of another hub than the one the screen was opened for. The placeholder is that other hub's address.")
    }
}

// MARK: Links (IA §3.1)

extension L {
    static func replaceTitle(_ hub: String, _ name: String) -> LocalizedStringResource {
        .init("ios.link.replace.title", defaultValue: "You're signed in to \(hub) as \(name)",
              comment: "Alert title when a link of a hub this iPhone is signed in to arrives. Placeholders: the hub's address, the person's name.")
    }

    static var replaceFlowTitle: LocalizedStringResource {
        .init("ios.link.replace.flow", defaultValue: "Open the new link?",
              comment: "Alert title when a link arrives while another link's steps are still open; continuing drops them.")
    }

    static var replaceText: LocalizedStringResource {
        .init("ios.link.replace.text", defaultValue: "Continue with this link? You'll be signed out of this hub on this iPhone first.",
              comment: "Alert text under the 'You're signed in to …' title.")
    }

    static var replaceAction: LocalizedStringResource {
        .init("ios.link.replace.action", defaultValue: "Continue", comment: "Alert button: goes on with the new link. Short.")
    }

    static func samePerson(_ name: String) -> LocalizedStringResource {
        .init("ios.link.same_person", defaultValue: "This iPhone is already connected as \(name).",
              comment: "Alert after opening a device link for the person this iPhone is already connected as.")
    }
}

// MARK: O3

extension L {
    static var checking: LocalizedStringResource {
        .init("onboarding.checking", defaultValue: "Checking the link…", comment: "Under a spinner while a link is checked.")
    }

    static var notHubTitle: LocalizedStringResource {
        .init("ios.link.not_hub.title", defaultValue: "This isn't a Family Hub",
              comment: "Title when a link's address does not answer as a hub.")
    }

    static func notHubText(_ address: String) -> LocalizedStringResource {
        .init("ios.link.not_hub.text", defaultValue: "The link leads to \(address), which doesn't answer as a Family Hub.",
              comment: "Text under 'This isn't a Family Hub'. The placeholder is the address.")
    }

    static var mismatch: LocalizedStringResource {
        .init("ios.link.mismatch", defaultValue: "The link's address doesn't match the hub it leads to, so the app won't open it.",
              comment: "Text when a link's address differs from the hub's own address.")
    }

    static var invalidTitle: LocalizedStringResource {
        .init("onboarding.invalid", defaultValue: "This link doesn't work", comment: "Title for a dead one-time link.")
    }

    static var invalidJoin: LocalizedStringResource {
        .init("onboarding.invalid.join", defaultValue: "It has expired or has already been used. Ask whoever invited you for a new one.",
              comment: "Text under 'This link doesn't work' for an invite (or a link of unknown kind).")
    }

    static var invalidDevice: LocalizedStringResource {
        .init("onboarding.invalid.device",
              defaultValue: "It has expired or has already been used. Create a new one on a device where you're signed in: Passkeys → Connect a device.",
              comment: "Text under 'This link doesn't work' for a device link.")
    }

    static var invalidRecovery: LocalizedStringResource {
        .init("onboarding.invalid.recovery",
              defaultValue: "It has expired, has already been used or was replaced by a newer one. Ask whoever restores your access for a new one.",
              comment: "Text under 'This link doesn't work' for a recovery link.")
    }

    static var hubTooOldTitle: LocalizedStringResource {
        .init("ios.hub.too_old.title", defaultValue: "The hub needs an update", comment: "Title when the hub is older than the app supports.")
    }

    static func hubTooOldText(_ hub: String, _ version: String) -> LocalizedStringResource {
        .init("ios.hub.too_old.text",
              defaultValue: "\(hub) runs Family Hub \(version). This app needs a newer one: ask the hub's administrator to update it.",
              comment: "Text under 'The hub needs an update'. Placeholders: the hub's address, its version (e.g. 1.4.0).")
    }

    static func hubTooOldUnknown(_ hub: String) -> LocalizedStringResource {
        .init("ios.hub.too_old.text.unknown",
              defaultValue: "\(hub) runs an older Family Hub. This app needs a newer one: ask the hub's administrator to update it.",
              comment: "Text under 'The hub needs an update' when the hub does not say its version. The placeholder is the hub's address.")
    }

    static var appTooOldTitle: LocalizedStringResource {
        .init("ios.app.too_old.title", defaultValue: "Update the app", comment: "Title when the hub is newer than the app understands.")
    }

    static var appTooOldText: LocalizedStringResource {
        .init("ios.app.too_old.text", defaultValue: "This hub is newer than the app. Update Family Hub in the App Store.",
              comment: "Text under 'Update the app'.")
    }

    static var appUpdate: LocalizedStringResource {
        .init("ios.app.update", defaultValue: "Open the App Store", comment: "Button: opens the App Store. Short.")
    }

    static var notAllowedTitle: LocalizedStringResource {
        .init("ios.hub.not_allowed.title", defaultValue: "This hub doesn't allow the app",
              comment: "Title when the hub has not switched sign-in from apps on.")
    }

    static var notAllowedText: LocalizedStringResource {
        .init("ios.hub.not_allowed.text",
              defaultValue: "Its administrator hasn't switched on sign-in from apps. Use the hub's website, or ask them to switch it on.",
              comment: "Text under 'This hub doesn't allow the app'.")
    }

    static var openWeb: LocalizedStringResource {
        .init("ios.hub.open_web", defaultValue: "Open the hub's website", comment: "Button or row: opens the hub's website in Safari.")
    }
}

// MARK: O4, O5, O6

extension L {
    static var start: LocalizedStringResource {
        .init("onboarding.start", defaultValue: "Get started", comment: "Button on a joining flow's first step. Short.")
    }

    static func step(_ n: Int, _ total: Int) -> LocalizedStringResource {
        .init("onboarding.step", defaultValue: "Step \(n) of \(total)",
              comment: "VoiceOver label of the progress dots of a joining flow.")
    }

    static func welcomeMemberTitle(_ family: String) -> LocalizedStringResource {
        .init("onboarding.welcome.member.title", defaultValue: "You're invited to the \(family) family",
              comment: "Joining as a member, first step: title. The placeholder is the family's name.")
    }

    static var welcomeMemberText: LocalizedStringResource {
        .init("onboarding.welcome.member.text", defaultValue: "School diary, kindergarten and more — right in ChatGPT and Claude. It takes a minute.",
              comment: "Joining as a member, first step: text.")
    }

    static func welcomeOwnerTitle(_ family: String) -> LocalizedStringResource {
        .init("onboarding.welcome.owner.title", defaultValue: "The \(family) family is waiting for you",
              comment: "Joining as a family's owner, first step: title. The placeholder is the family's name.")
    }

    static var welcomeOwnerText: LocalizedStringResource {
        .init("onboarding.welcome.owner.text", defaultValue: "You'll be its owner: switch on services and invite your people. It takes a minute.",
              comment: "Joining as a family's owner, first step: text.")
    }

    static func welcomeCoOwnerTitle(_ family: String) -> LocalizedStringResource {
        .init("onboarding.welcome.co_owner.title", defaultValue: "Join \(family) as a co-owner",
              comment: "Joining as a co-owner, first step: title. The placeholder is the family's name.")
    }

    static var welcomeCoOwnerText: LocalizedStringResource {
        .init("onboarding.welcome.co_owner.text",
              defaultValue: "You'll run it together with the owner: invite people and decide who can use what. It takes a minute.",
              comment: "Joining as a co-owner, first step: text.")
    }

    static var welcomeDeviceTitle: LocalizedStringResource {
        .init("onboarding.welcome.device.title", defaultValue: "Connect this device",
              comment: "Opening a device link, first step: title.")
    }

    static var welcomeDeviceText: LocalizedStringResource {
        .init("onboarding.welcome.device.text",
              defaultValue: "This device gets its own passkey: Face ID, Touch ID or the screen lock. Your other passkeys and devices stay as they are. The link works once.",
              comment: "Opening a device link, first step: text.")
    }

    static func welcomeWho(_ name: String, _ family: String) -> LocalizedStringResource {
        .init("onboarding.welcome.who", defaultValue: "You'll sign in as \(name) in \(family).",
              comment: "Opening a device or recovery link: who the person signs in as. Placeholders: the person's name, the family's name.")
    }

    static var welcomeRecoveryTitle: LocalizedStringResource {
        .init("onboarding.welcome.recovery.title", defaultValue: "Restore access",
              comment: "Opening a recovery link, first step: title.")
    }

    static func welcomeRecoveryBy(_ name: String) -> LocalizedStringResource {
        .init("onboarding.welcome.recovery.by", defaultValue: "Link from \(name)",
              comment: "Opening a recovery link: who made the link. The placeholder is that person's name.")
    }

    static var recoveryConsequences: LocalizedStringResource {
        .init("recovery.consequences", defaultValue: "What happens", comment: "Header over the list of a recovery's consequences.")
    }

    static func recoveryWipe(_ name: String) -> LocalizedStringResource {
        .init("recovery.consequence.wipe", defaultValue: "\(name): every old passkey and session is removed, on every device.",
              comment: "A recovery's consequence. The placeholder is the person's name.")
    }

    static var recoveryKeep: LocalizedStringResource {
        .init("recovery.consequence.keep",
              defaultValue: "The account, role, access term, permissions and ChatGPT and Claude connections stay.",
              comment: "A recovery's consequence.")
    }

    static func recoveryLog(_ name: String) -> LocalizedStringResource {
        .init("recovery.consequence.log",
              defaultValue: "It goes into the family's log, and \(name) will see who restored the access and when.",
              comment: "A recovery's consequence. The placeholder is the person's name.")
    }

    static func recoveryNotYou(_ name: String) -> LocalizedStringResource {
        .init("recovery.consequence.notyou", defaultValue: "If you aren't \(name), close this page: the link isn't meant for you.",
              comment: "A recovery's consequence. The placeholder is the person's name.")
    }

    static var nameTitle: LocalizedStringResource {
        .init("onboarding.name.title", defaultValue: "What's your name?", comment: "Joining: the name step's title.")
    }

    static var nameText: LocalizedStringResource {
        .init("onboarding.name.text", defaultValue: "This is how your family will see you.", comment: "Joining: the name step's text.")
    }

    static var nameLabel: LocalizedStringResource {
        .init("onboarding.name.label", defaultValue: "Your name", comment: "Joining: the name field's label.")
    }

    static var namePlaceholder: LocalizedStringResource {
        .init("onboarding.name.placeholder", defaultValue: "First name", comment: "Joining: the name field's placeholder.")
    }

    static var familyTitle: LocalizedStringResource {
        .init("onboarding.family.title", defaultValue: "What's your family called?", comment: "Joining as an owner: the family step's title.")
    }

    static var familyText: LocalizedStringResource {
        .init("onboarding.family.text", defaultValue: "Everyone you invite will see this name.", comment: "Joining as an owner: the family step's text.")
    }

    static var familyLabel: LocalizedStringResource {
        .init("onboarding.family.label", defaultValue: "Family name", comment: "Joining as an owner: the family field's label.")
    }

    static var familyPlaceholder: LocalizedStringResource {
        .init("onboarding.family.placeholder", defaultValue: "For example, The Smiths",
              comment: "Joining as an owner: the family field's placeholder; use a common family name of the language.")
    }

    static func familyPreview(_ name: String) -> LocalizedStringResource {
        .init("onboarding.family.preview", defaultValue: "Invitees will see: \(name)",
              comment: "Under the family field: how the name looks. The placeholder is the typed name.")
    }

    static var passkeyTitleFaceID: LocalizedStringResource {
        .init("onboarding.passkey.title.faceid", defaultValue: "Sign in with Face ID", comment: "The passkey step's title on a Face ID iPhone.")
    }

    static var passkeyTitleTouchID: LocalizedStringResource {
        .init("onboarding.passkey.title.touchid", defaultValue: "Sign in with Touch ID", comment: "The passkey step's title on a Touch ID iPhone.")
    }

    static var passkeyTitlePasskey: LocalizedStringResource {
        .init("onboarding.passkey.title.passkey", defaultValue: "Your passkey", comment: "The passkey step's title without biometrics.")
    }

    static var passkeyTextApp: LocalizedStringResource {
        .init("ios.onboarding.passkey.text.app",
              defaultValue: "There's no password. The key is kept by this app in your iCloud Keychain, so it's on every iPhone with your Apple ID.",
              comment: "The passkey step's text: the app keeps the sign-in key itself, in the iCloud Keychain.")
    }

    static var passkeyTextRecovery: LocalizedStringResource {
        .init("onboarding.passkey.text.recovery", defaultValue: "There's no password. The new passkey replaces all the old ones.",
              comment: "The passkey step's text when restoring access.")
    }

    static var passkeyButton: LocalizedStringResource {
        .init("onboarding.passkey.button", defaultValue: "Create passkey", comment: "The passkey step's button. Short.")
    }

    static var passkeyCancelled: LocalizedStringResource {
        .init("onboarding.passkey.cancelled", defaultValue: "The passkey wasn't created. Try again.",
              comment: "Under the passkey button: Face ID was cancelled.")
    }

    static var passkeyExists: LocalizedStringResource {
        .init("onboarding.passkey.exists", defaultValue: "This device already has a passkey for the hub. Just sign in.",
              comment: "Under the passkey button: this device already has a key for the hub.")
    }

    static var passkeyFailed: LocalizedStringResource {
        .init("onboarding.passkey.failed", defaultValue: "The hub didn't accept this passkey. Try again.",
              comment: "Under the passkey button: the hub refused it.")
    }

    static func doneTitle(_ name: String) -> LocalizedStringResource {
        .init("onboarding.done.title", defaultValue: "All set, \(name)!", comment: "Joining: the last step's title. The placeholder is the person's name.")
    }

    static func doneMember(_ family: String) -> LocalizedStringResource {
        .init("onboarding.done.member", defaultValue: "You're in \(family). Now connect the services to ChatGPT or Claude.",
              comment: "Joining as a member: the last step's text. The placeholder is the family's name.")
    }

    static func doneOwner(_ family: String) -> LocalizedStringResource {
        .init("onboarding.done.owner", defaultValue: "\(family) is yours. Switch on services and invite your people.",
              comment: "Joining as an owner: the last step's text. The placeholder is the family's name.")
    }

    static func doneCoOwner(_ family: String) -> LocalizedStringResource {
        .init("onboarding.done.co_owner", defaultValue: "You're a co-owner of \(family). Now connect ChatGPT or Claude.",
              comment: "Joining as a co-owner: the last step's text. The placeholder is the family's name.")
    }

    static func doneDevice(_ family: String) -> LocalizedStringResource {
        .init("onboarding.done.device", defaultValue: "This device is connected to \(family).",
              comment: "A device link: the last step's text. The placeholder is the family's name.")
    }

    static func doneRecovery(_ family: String) -> LocalizedStringResource {
        .init("onboarding.done.recovery", defaultValue: "Your access to \(family) is back. The old passkeys no longer work.",
              comment: "A recovery link: the last step's text. The placeholder is the family's name.")
    }

    static var doneButton: LocalizedStringResource {
        .init("onboarding.done.button", defaultValue: "Open services", comment: "Joining: the last step's button, opens the Services tab. Short.")
    }

    static func registerReason(_ hub: String) -> LocalizedStringResource {
        .init("ios.reason.register", defaultValue: "Create a sign-in key for \(hub)",
              comment: "The reason shown with Face ID when the app makes its own sign-in key for a hub. The placeholder is the hub's address.")
    }

    static func signInReason(_ hub: String) -> LocalizedStringResource {
        .init("ios.reason.signin", defaultValue: "Sign in to \(hub)",
              comment: "The reason shown with Face ID when the app signs in to a hub with its own key. The placeholder is the hub's address.")
    }
}

// MARK: O1a

extension L {
    static var addressTitle: LocalizedStringResource {
        .init("ios.address.title", defaultValue: "Your hub's address",
              comment: "Title of the screen where the person types their hub's web address (after 'I already have an account').")
    }

    static var addressText: LocalizedStringResource {
        .init("ios.address.text", defaultValue: "The address you open your hub at in a browser.",
              comment: "The hub address screen, under the title.")
    }

    static var addressField: LocalizedStringResource {
        .init("ios.address.field", defaultValue: "Hub address",
              comment: "The hub address screen: the text field's accessibility label (its placeholder is an example address).")
    }

    static var addressContinue: LocalizedStringResource {
        .init("ios.address.continue", defaultValue: "Continue",
              comment: "The hub address screen's main button: checks the address and opens the hub's sign-in. Short.")
    }

    static var addressLinkedTitle: LocalizedStringResource {
        .init("ios.address.linked.title", defaultValue: "Connect to this hub?",
              comment: "The hub address screen when a link prefilled the address: title.")
    }

    static var addressLinkedText: LocalizedStringResource {
        .init("ios.address.linked.text",
              defaultValue: "A link asked to connect the app to the address below. Continue only if you know it.",
              comment: "The hub address screen when a link prefilled the address: text under the title. The address is shown below it.")
    }

    static var confirmHubText: LocalizedStringResource {
        .init("ios.link.confirm.text",
              defaultValue: "This link wants to connect the app to the hub at the address below. Continue only if you know it.",
              comment: "Screen shown before the hub's own page opens for a link (scanned or pasted) to a hub this iPhone does not know: text under the hub's name. The address is shown below it.")
    }

    static var confirmHubContinue: LocalizedStringResource {
        .init("ios.link.confirm.continue", defaultValue: "Continue",
              comment: "Button on the screen that asks to confirm a hub's address: opens the hub's own page. Short.")
    }

    static var addressRefused: LocalizedStringResource {
        .init("ios.address.refused",
              defaultValue: "That doesn't look like a hub address. Type it the way you open it in a browser, for example family.example.com.",
              comment: "The hub address screen, red text under the field when the typed text is not a hub's web address. Keep the example address family.example.com unchanged.")
    }
}

// MARK: O7 through the hub's website (app connect)

extension L {
    static var siteButton: LocalizedStringResource {
        .init("ios.login.site", defaultValue: "Sign in through the hub's website",
              comment: "The sign-in screen's main button when this iPhone has no key for the hub: opens the hub's own website in a system sheet, where the person signs in with their passkey and confirms connecting the app.")
    }

    static var siteText: LocalizedStringResource {
        .init("ios.login.site.text",
              defaultValue: "The hub's website opens here. Sign in there with your passkey and confirm, and this iPhone gets its own key for the hub.",
              comment: "The sign-in screen's text under the hub's name when this iPhone has no key for the hub yet (the button opens the hub's website).")
    }

    static var connectFailedTitle: LocalizedStringResource {
        .init("ios.connect.failed.title", defaultValue: "Not connected",
              comment: "Title when connecting the app through the hub's website did not finish (the one-time code expired or was used).")
    }

    static var attestUnsupported: LocalizedStringResource {
        .init("ios.attest.unsupported.text", defaultValue: "This iPhone can't prove the app is genuine.",
              comment: "Text when the hub asks the app to prove it is genuine (Apple's App Attest) and this iPhone can't, or the hub does not accept the proof. Connecting stops; trying again does not help.")
    }

    static var attestFailed: LocalizedStringResource {
        .init("ios.attest.failed.text", defaultValue: "Apple's verification service didn't answer. Try again.",
              comment: "Text when Apple's App Attest service failed while the app proves it is genuine to the hub. A retry button goes with it.")
    }

    static var connectStartAgain: LocalizedStringResource {
        .init("ios.connect.start_again", defaultValue: "The connection didn't finish in time. Start again.",
              comment: "Text when connecting the app through the hub's website did not finish (the one-time code expired, was used, or the answer was not this attempt's).")
    }
}

// MARK: O7, O10

extension L {
    static var loginButton: LocalizedStringResource {
        .init("login.button", defaultValue: "Sign in", comment: "The sign-in screen's button. Short.")
    }

    static var loginWaiting: LocalizedStringResource {
        .init("login.waiting", defaultValue: "Waiting for confirmation…", comment: "The sign-in button while Face ID runs.")
    }

    static var loginSubtitleFaceID: LocalizedStringResource {
        .init("login.subtitle.faceid", defaultValue: "Sign in with Face ID", comment: "The sign-in screen's subtitle on a Face ID iPhone.")
    }

    static var loginSubtitleTouchID: LocalizedStringResource {
        .init("login.subtitle.touchid", defaultValue: "Sign in with Touch ID", comment: "The sign-in screen's subtitle on a Touch ID iPhone.")
    }

    static var loginSubtitlePasskey: LocalizedStringResource {
        .init("login.subtitle.passkey", defaultValue: "Sign in with your passkey", comment: "The sign-in screen's subtitle without biometrics.")
    }

    static var loginFootnote: LocalizedStringResource {
        .init("login.footnote", defaultValue: "No password — just Face ID or Touch ID. No passkey yet? Ask your family for an invite link.",
              comment: "The sign-in screen's footnote.")
    }

    static var loginCancelled: LocalizedStringResource {
        .init("login.cancelled", defaultValue: "Sign-in cancelled. Tap Sign in to try again.",
              comment: "The sign-in screen's footnote after Face ID was cancelled. 'Sign in' is the button's name.")
    }

    static var loginFailed: LocalizedStringResource {
        .init("login.failed", defaultValue: "This passkey doesn't open the hub. Try another one or ask your family for a new link.",
              comment: "The sign-in screen's footnote when the hub refused the passkey.")
    }

    static var loginEnded: LocalizedStringResource {
        .init("login.ended", defaultValue: "Your access has ended. Ask the owner to extend it.",
              comment: "The sign-in screen's footnote when the person's access term is over.")
    }

    static var otherHub: LocalizedStringResource {
        .init("ios.login.other_hub", defaultValue: "Another hub", comment: "Plain button: picks another saved hub. Short.")
    }

    static var chooseAccount: LocalizedStringResource {
        .init("ios.login.choose", defaultValue: "Sign in as",
              comment: "Title of the list of people to sign in as, when this iPhone holds keys of several people for one hub.")
    }

    static var recoveryNoticeTitle: LocalizedStringResource {
        .init("recovery.notice.title", defaultValue: "Access restored", comment: "Alert title after the person's access was restored.")
    }

    static func recoveryNoticeText(_ name: String, _ when: String) -> LocalizedStringResource {
        .init("recovery.notice.text", defaultValue: "\(name) restored your access on \(when). Your old passkeys and sessions were removed.",
              comment: "Alert text after a recovery. Placeholders: who restored the access, the date and time.")
    }

    static var recoveryNoticeOK: LocalizedStringResource {
        .init("recovery.notice.ok", defaultValue: "OK", comment: "The recovery alert's button. Short.")
    }
}
