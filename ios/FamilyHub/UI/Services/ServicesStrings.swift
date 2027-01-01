import Foundation

// The words of the Сервисы tab (C1–C4), in their own table `Services.xcstrings`. Keys are the web's i18n keys where the
// text is the same (the gatekeeper UI's `connect.*`, the hub web's `service.*`, `setup.*`, `stepup.action.*`), and
// `ios.services.*` for the app's own.

extension L {
    /// The Сервисы tab's words.
    enum Services {}
}

// MARK: C1 Сервисы

extension L.Services {
    static var title: LocalizedStringResource {
        .init("connect.title", defaultValue: "Services", table: "Services",
              comment: "The large title of the Services tab: the family's services (modules) an assistant connects to.")
    }

    static var intro: LocalizedStringResource {
        .init("connect.intro", defaultValue: "Connect them to ChatGPT or Claude — every service has its own address.",
              table: "Services", comment: "One line under the Services title, above the list of services.")
    }

    static var statusOK: LocalizedStringResource {
        .init("service.ok", defaultValue: "Working", table: "Services",
              comment: "A service's status capsule: it is on, set up and answers. Short.")
    }

    static var statusSetup: LocalizedStringResource {
        .init("service.setup", defaultValue: "Needs setup", table: "Services",
              comment: "A service's status capsule: it is on but not set up yet. Short.")
    }

    static var statusDown: LocalizedStringResource {
        .init("service.down", defaultValue: "Not responding", table: "Services",
              comment: "A service's status capsule: it is set up but does not answer. Short.")
    }

    static var statusOff: LocalizedStringResource {
        .init("service.off", defaultValue: "Off", table: "Services",
              comment: "A service's status capsule: the family's owner switched it off. Short.")
    }

    static var leavingOff: LocalizedStringResource {
        .init("connect.leaving.off", defaultValue: "This service is switched off", table: "Services",
              comment: "Under a service the person is still signed in to, though the owner switched it off: they can only sign out of it.")
    }

    static var leavingHidden: LocalizedStringResource {
        .init("connect.leaving.hidden", defaultValue: "This service is no longer available", table: "Services",
              comment: "Under a service the person is still signed in to, though the hub's administrator took it away from the family: they can only sign out of it.")
    }

    static var emptyTitle: LocalizedStringResource {
        .init("connect.empty.title", defaultValue: "No services yet", table: "Services",
              comment: "Title of the empty Services tab.")
    }

    static var emptyText: LocalizedStringResource {
        .init("connect.empty.text", defaultValue: "The hub's administrator hasn't opened any services to your family yet.",
              table: "Services", comment: "Text of the empty Services tab when the hub offers the family nothing.")
    }

    static var emptyMember: LocalizedStringResource {
        .init("connect.empty.member", defaultValue: "Your family's owner hasn't switched on any services yet.",
              table: "Services", comment: "Text of the empty Services tab for a family member: the owner has switched nothing on.")
    }

    static var emptyAdmin: LocalizedStringResource {
        .init("connect.empty.admin", defaultValue: "Install the first module — the school diary, for example.",
              table: "Services", comment: "Text of the empty Services tab for the hub's administrator, who can install modules.")
    }

    static var install: LocalizedStringResource {
        .init("connect.empty.install", defaultValue: "Install a module", table: "Services",
              comment: "Button on the empty Services tab for the hub's administrator: opens the module installation.")
    }
}

// MARK: C2 a service

extension L.Services {
    static var address: LocalizedStringResource {
        .init("connect.address", defaultValue: "Connection address", table: "Services",
              comment: "Section header over a service's address (a URL) that an assistant connects to.")
    }

    static var chatGPT: LocalizedStringResource {
        .init("connect.chatgpt", defaultValue: "Connect in ChatGPT", table: "Services",
              comment: "Button: opens a sheet that shows how to add the service in ChatGPT (ChatGPT adds connectors only on its website). ChatGPT is a brand.")
    }

    static var claude: LocalizedStringResource {
        .init("connect.claude", defaultValue: "Connect in Claude", table: "Services",
              comment: "Button: opens Claude's page to add the service, with its address filled in. Claude is a brand.")
    }

    static var hint: LocalizedStringResource {
        .init("connect.hint",
              defaultValue: "Claude opens its add dialog with the address filled in. ChatGPT adds connectors only on its website: the button shows you how. Then confirm the sign-in here.",
              table: "Services", comment: "Footnote under the two Connect buttons: how adding the service to an assistant goes.")
    }

    static var notConfiguredMember: LocalizedStringResource {
        .init("connect.not_configured.member",
              defaultValue: "Your family's owner hasn't set this service up yet: you can connect, but it won't answer until then.",
              table: "Services", comment: "Footnote under the Connect buttons for a member, when the family's service is not set up yet.")
    }

    static var connections: LocalizedStringResource {
        .init("connect.connections", defaultValue: "Connections", table: "Services",
              comment: "Section header: the assistants (ChatGPT, Claude) connected to this service.")
    }

    static var connectionsNone: LocalizedStringResource {
        .init("connect.connections.none", defaultValue: "Not connected to any assistant yet.", table: "Services",
              comment: "In the Connections section when no assistant is connected to the service.")
    }

    static func connectedOn(_ date: String) -> LocalizedStringResource {
        .init("connect.connected_on", defaultValue: "since \(date)", table: "Services",
              comment: "A connection's subtitle: since when it exists. The placeholder is a date (\"3 December\"). Lowercase: it follows other words after a dot.")
    }

    static func used(_ time: String) -> LocalizedStringResource {
        .init("connect.used", defaultValue: "last used \(time)", table: "Services",
              comment: "A connection's subtitle: when the assistant last used it. The placeholder is a relative time (\"2 hr. ago\") or a date.")
    }

    static var revoke: LocalizedStringResource {
        .init("connect.revoke", defaultValue: "Disconnect", table: "Services",
              comment: "Button on a connection, and the action of its confirmation: the assistant loses access to the service. Short.")
    }

    static func revokeConfirm(_ assistant: String, _ module: String) -> LocalizedStringResource {
        .init("connect.revoke.confirm", defaultValue: "Disconnect \(assistant) from \(module)?", table: "Services",
              comment: "Title of the confirmation before disconnecting an assistant. Placeholders: the assistant (ChatGPT), the service's name in quotes.")
    }

    static var revokeText: LocalizedStringResource {
        .init("connect.revoke.text", defaultValue: "The assistant loses access at once. You can connect it again at any time.",
              table: "Services", comment: "Text of the confirmation before disconnecting your own assistant.")
    }

    static func revokeOther(_ name: String) -> LocalizedStringResource {
        .init("connect.revoke.other", defaultValue: "\(name) loses this access at once.", table: "Services",
              comment: "Text of the confirmation when the owner disconnects someone else's assistant. The placeholder is that person's name.")
    }

    static func revokeLabel(_ assistant: String, _ name: String) -> LocalizedStringResource {
        .init("connect.revoke.label", defaultValue: "Disconnect \(assistant) (\(name))", table: "Services",
              comment: "VoiceOver label of a connection's Disconnect button. Placeholders: the assistant, the person whose connection it is.")
    }

    static func revoked(_ assistant: String) -> LocalizedStringResource {
        .init("connect.revoked", defaultValue: "\(assistant) disconnected", table: "Services",
              comment: "Capsule after an assistant was disconnected. The placeholder is the assistant (Claude).")
    }

    static var site: LocalizedStringResource {
        .init("connect.site", defaultValue: "Legacy ChatGPT Site", table: "Services",
              comment: "Subtitle of a connection that is an old ChatGPT Site's standing key rather than an assistant.")
    }

    static var siteFallback: LocalizedStringResource {
        .init("connect.site.fallback", defaultValue: "ChatGPT Site", table: "Services",
              comment: "The name of a ChatGPT Site's key that has no label of its own.")
    }

    static var siteRevoke: LocalizedStringResource {
        .init("connect.site.revoke", defaultValue: "Revoke", table: "Services",
              comment: "Button on a ChatGPT Site's key, and the action of its confirmation: the key stops working. Short.")
    }

    static func siteRevokeConfirm(_ label: String) -> LocalizedStringResource {
        .init("connect.site.revoke.confirm", defaultValue: "Revoke the key \(label)?", table: "Services",
              comment: "Title of the confirmation before revoking a ChatGPT Site's key. The placeholder is the key's name in quotes.")
    }

    static var siteRevokeText: LocalizedStringResource {
        .init("connect.site.revoke.text",
              defaultValue: "The Site using this key stops getting data at once. A new key comes from the hub's admin.",
              table: "Services", comment: "Text of the confirmation before revoking a ChatGPT Site's key.")
    }

    static func siteRevokeLabel(_ label: String, _ name: String) -> LocalizedStringResource {
        .init("connect.site.revoke.label", defaultValue: "Revoke the key \(label) (\(name))", table: "Services",
              comment: "VoiceOver label of a Site key's Revoke button. Placeholders: the key's name, the person it belongs to.")
    }

    static func siteRevoked(_ label: String) -> LocalizedStringResource {
        .init("connect.site.revoked", defaultValue: "Key \(label) revoked", table: "Services",
              comment: "Capsule after a ChatGPT Site's key was revoked. The placeholder is the key's name in quotes.")
    }

    static var setup: LocalizedStringResource {
        .init("connect.setup", defaultValue: "Setup", table: "Services",
              comment: "Row on a service's page (the family's owner): opens the service's setup form.")
    }

    static var setupDone: LocalizedStringResource {
        .init("connect.setup.done", defaultValue: "Done", table: "Services",
              comment: "The value of the Setup row when the service is set up. Short.")
    }

    static var setupNeeded: LocalizedStringResource {
        .init("connect.setup.needed", defaultValue: "Needs setup", table: "Services",
              comment: "The value of the Setup row when the service is not set up yet. Short.")
    }

    static func setupMine(_ module: String) -> LocalizedStringResource {
        .init("connect.setup.mine", defaultValue: "My \(module)", table: "Services",
              comment: "Row of a personal service, which every person sets up for themselves: opens the person's own setup. The placeholder is the service's name.")
    }

    static var enabled: LocalizedStringResource {
        .init("connect.enabled", defaultValue: "On for the family", table: "Services",
              comment: "Switch on a service's page (the family's owner): the service is on for the whole family.")
    }

    static var enabledOff: LocalizedStringResource {
        .init("connect.enabled.off", defaultValue: "Switch it on so your family can connect it to their assistants.",
              table: "Services", comment: "Under the family switch while the service is off.")
    }

    // MARK: Who can use it (the owner's per-person access)

    static var access: LocalizedStringResource {
        .init("access.title", defaultValue: "Who can use it", table: "Services",
              comment: "Row on a service's page (the family's owner) and the title of its sheet: which people of the family may use the service.")
    }

    static var accessAll: LocalizedStringResource {
        .init("access.all", defaultValue: "Whole family", table: "Services",
              comment: "The value of the \"Who can use it\" row and the first choice in its sheet's segmented control: every person of the family may use the service. Short.")
    }

    static var accessSelected: LocalizedStringResource {
        .init("access.selected", defaultValue: "Selected people", table: "Services",
              comment: "The second choice in the sheet's segmented control: only the people the owner ticks may use the service. Short.")
    }

    static var accessPeople: LocalizedStringResource {
        .init("access.people", defaultValue: "People", table: "Services",
              comment: "Header of the list of the family's people in the \"Who can use it\" sheet. Short.")
    }

    static var accessOwner: LocalizedStringResource {
        .init("access.owner", defaultValue: "Owner · always has access", table: "Services",
              comment: "Under the owner's name in the \"Who can use it\" sheet, whose row is ticked and cannot be changed. Keep the dot between the two parts.")
    }

    static var accessFooter: LocalizedStringResource {
        .init("access.footer", defaultValue: "People you leave out lose their connections to this service at once. Their data in it stays.",
              table: "Services",
              comment: "Footer of the people list in the \"Who can use it\" sheet: what leaving someone out does.")
    }

    static var accessOnlyYou: LocalizedStringResource {
        .init("access.only_you", defaultValue: "Only you", table: "Services",
              comment: "The value of the \"Who can use it\" row when no one but the owner may use the service. Short.")
    }

    static func accessYouAnd(_ names: String) -> LocalizedStringResource {
        .init("access.you_and", defaultValue: "You, \(names)", table: "Services",
              comment: "The value of the \"Who can use it\" row: the owner (\"You\") and one or two other people. The placeholder is their names, already joined by commas, e.g. \"Bob, Dana\"; keep it as it is. Short.")
    }

    static func accessYouAndMore(_ count: Int) -> LocalizedStringResource {
        .init("access.you_and_more", defaultValue: "You and \(count) more", table: "Services",
              comment: "The value of the \"Who can use it\" row: the owner (\"You\") and three or more other people. The placeholder is how many others. Short.")
    }

    static var notFoundTitle: LocalizedStringResource {
        .init("notfound.title", defaultValue: "This page doesn't exist", table: "Services",
              comment: "Title shown when the service whose page was open is gone.")
    }

    static var home: LocalizedStringResource {
        .init("common.home", defaultValue: "Go home", table: "Services",
              comment: "Button under a gone page: back to the services list. Short.")
    }
}

// MARK: C3 setup

extension L.Services {
    static func setupTitle(_ module: String) -> LocalizedStringResource {
        .init("setup.title", defaultValue: "Setup: \(module)", table: "Services",
              comment: "Title of the setup sheet of a service. The placeholder is the service's name.")
    }

    static var setupText: LocalizedStringResource {
        .init("setup.text",
              defaultValue: "Only the service gets these and keeps them encrypted. The hub never shows them — not even to you.",
              table: "Services", comment: "Text at the top of a setup form (logins, passwords of a service).")
    }

    static func setupStep(_ n: Int, _ total: Int) -> LocalizedStringResource {
        .init("setup.step", defaultValue: "Step \(n) of \(total)", table: "Services",
              comment: "Above a stepped setup form's fields. Placeholders: the step's number, the number of steps.")
    }

    static var setupFooter: LocalizedStringResource {
        .init("setup.footer", defaultValue: "The service checks them by itself once you save.", table: "Services",
              comment: "Under a setup form's fields.")
    }

    static var setupFooterNext: LocalizedStringResource {
        .init("setup.footer.next", defaultValue: "The service checks them on the next step.", table: "Services",
              comment: "Under the fields of a setup step that is not the last one (its button is Next, nothing is saved yet).")
    }

    static var setupRefreshFailed: LocalizedStringResource {
        .init("setup.refresh.failed", defaultValue: "Couldn't refresh. The code may be out of date.", table: "Services",
              comment: "Above a Retry button, on a setup step that shows a code: reading the service again failed several times in a row, so the screen stopped checking by itself.")
    }

    static var setupCheck: LocalizedStringResource {
        .init("setup.check", defaultValue: "Check", table: "Services",
              comment: "Button of a setup step that only shows a code to type on another device: asks the service again whether that is done. Short, a verb.")
    }

    static var setupWaiting: LocalizedStringResource {
        .init("setup.waiting", defaultValue: "This screen checks again by itself every few seconds.", table: "Services",
              comment: "Under a code a setup step shows (to type on another device): the app asks the service again on its own while the screen is open.")
    }

    static var setupCodePending: LocalizedStringResource {
        .init("setup.code.pending", defaultValue: "Waiting for the code", table: "Services",
              comment: "Where a setup step's code goes, while the service has not given it yet (next to a spinner; also read by VoiceOver).")
    }

    static var optional: LocalizedStringResource {
        .init("common.optional", defaultValue: "optional", table: "Services",
              comment: "A small badge next to a setup field that may stay empty. Lowercase, short.")
    }

    static var required: LocalizedStringResource {
        .init("form.required", defaultValue: "Fill in this field", table: "Services",
              comment: "Under a required setup field left empty.")
    }

    static var placeholderSet: LocalizedStringResource {
        .init("setup.placeholder.set", defaultValue: "Saved — leave empty to keep", table: "Services",
              comment: "Placeholder of a setup field whose value the service already keeps: an empty field changes nothing.")
    }

    static var sealedHint: LocalizedStringResource {
        .init("setup.sealed.hint", defaultValue: "Encrypted right on this device — the hub never sees it.", table: "Services",
              comment: "Under a setup field whose value is encrypted on the phone before it is sent.")
    }

    static var sealedLong: LocalizedStringResource {
        .init("setup.sealed.long", defaultValue: "Too long for this field", table: "Services",
              comment: "Under an encrypted setup field whose value is too long to encrypt.")
    }

    static var sealedBadKey: LocalizedStringResource {
        .init("setup.sealed.bad_key",
              defaultValue: "Couldn't encrypt this: the service's key didn't fit. Try again a little later.",
              table: "Services", comment: "A setup form's problem: the service's encryption key could not be used, nothing was sent.")
    }

    static var errorGeneric: LocalizedStringResource {
        .init("setup.error.generic", defaultValue: "The service didn't accept these. Check them and save again.",
              table: "Services", comment: "A setup form's problem: the service refused the values, for a reason it has no words for.")
    }

    static var errorInvalidCredentials: LocalizedStringResource {
        .init("setup.error.invalid_credentials",
              defaultValue: "The service couldn't sign in with these. Check the login and password.", table: "Services",
              comment: "A setup form's problem: the service could not sign in with the login and password.")
    }

    static func errorKeyExpired(_ fields: String) -> LocalizedStringResource {
        .init("setup.error.key_expired", defaultValue: "The encryption key changed while you were typing. Enter again: \(fields).",
              table: "Services", comment: "A setup form's problem: the service's key changed, the encrypted fields must be typed again. The placeholder lists the fields' names in quotes.")
    }

    static var saved: LocalizedStringResource {
        .init("setup.saved", defaultValue: "Settings saved", table: "Services",
              comment: "Capsule after a service's setup was saved and accepted.")
    }

    static var save: LocalizedStringResource {
        .init("common.save", defaultValue: "Save", table: "Services", comment: "Button of a setup form's last step. Short.")
    }

    static var done: LocalizedStringResource {
        .init("setup.done",
              defaultValue: "The service is set up. To change anything, reset the setup and set it up again.",
              table: "Services", comment: "A finished stepped setup of the family's service: no form, only this and the reset.")
    }

    static var donePerson: LocalizedStringResource {
        .init("setup.done.person", defaultValue: "You're signed in. To change anything, sign out and set it up again.",
              table: "Services", comment: "A finished stepped personal setup: no form, only this and Sign out.")
    }

    static var reset: LocalizedStringResource {
        .init("setup.reset", defaultValue: "Reset setup", table: "Services",
              comment: "Red row of a setup form, and the action of its confirmation: the service forgets the family's settings.")
    }

    static func resetConfirm(_ module: String) -> LocalizedStringResource {
        .init("setup.reset.confirm", defaultValue: "Reset the setup of \(module)?", table: "Services",
              comment: "Title of the confirmation before resetting a setup. The placeholder is the service's name in quotes.")
    }

    static var resetText: LocalizedStringResource {
        .init("setup.reset.text",
              defaultValue: "The service forgets these settings and stops working for the family until it's set up again.",
              table: "Services", comment: "Text of the confirmation before resetting a setup.")
    }

    static func resetDone(_ module: String) -> LocalizedStringResource {
        .init("setup.reset.done", defaultValue: "\(module) setup reset", table: "Services",
              comment: "Capsule after a setup was reset. The placeholder is the service's name in quotes.")
    }

    static var signOut: LocalizedStringResource {
        .init("setup.signout", defaultValue: "Sign out", table: "Services",
              comment: "Red row of a personal service, and the action of its confirmation: the service forgets the person.")
    }

    static func signOutConfirm(_ module: String) -> LocalizedStringResource {
        .init("setup.signout.confirm", defaultValue: "Sign out of \(module)?", table: "Services",
              comment: "Title of the confirmation before signing out of a personal service. The placeholder is the service's name in quotes.")
    }

    static var signOutText: LocalizedStringResource {
        .init("setup.signout.text",
              defaultValue: "The service forgets you: it signs out of your account and erases your data. You can set it up again any time.",
              table: "Services", comment: "Text of the confirmation before signing out of a personal service.")
    }

    static var signOutTextOff: LocalizedStringResource {
        .init("setup.signout.text.off",
              defaultValue: "The service forgets you: it signs out of your account and erases your data. While it is off, you can't sign in again.",
              table: "Services", comment: "Text of the confirmation before signing out of a personal service that is switched off.")
    }

    static func signOutDone(_ module: String) -> LocalizedStringResource {
        .init("setup.signout.done", defaultValue: "Signed out of \(module)", table: "Services",
              comment: "Capsule after signing out of a personal service. The placeholder is the service's name in quotes.")
    }

    static var startOver: LocalizedStringResource {
        .init("setup.start_over", defaultValue: "Start over", table: "Services",
              comment: "Row of a stepped setup halfway through: clears it and goes back to the first step.")
    }

    static var show: LocalizedStringResource {
        .init("common.show", defaultValue: "Show", table: "Services",
              comment: "VoiceOver label of the eye button that shows a hidden setup value. Short.")
    }

    static var hide: LocalizedStringResource {
        .init("common.hide", defaultValue: "Hide", table: "Services",
              comment: "VoiceOver label of the eye button that hides a shown setup value. Short.")
    }
}

// MARK: Step-up reasons (the action, after "To …, confirm with Face ID")

extension L.Services {
    static func stepUpSetup(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.setup", defaultValue: "change the setup of \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpReset(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.reset", defaultValue: "reset the setup of \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpSignOut(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.signout", defaultValue: "sign out of \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpStartOver(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.start_over", defaultValue: "start the setup of \(module) over", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpEnable(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.enable", defaultValue: "switch on \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpDisable(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.disable", defaultValue: "switch off \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static func stepUpAccess(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.access", defaultValue: "change who can use \(module)", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes.")
    }

    static var stepUpSiteRevoke: LocalizedStringResource {
        .init("stepup.action.site_revoke", defaultValue: "revoke a Site key", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase: revoking a ChatGPT Site's key.")
    }

    static var stepUpDeviceLink: LocalizedStringResource {
        .init("stepup.action.device_link", defaultValue: "connect a device", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase: making a one-time link that adds a passkey for the browser.")
    }
}

// MARK: C4 the browser's passkey (a hub not built into the app)

extension L.Services {
    static var browserKeyTitle: LocalizedStringResource {
        .init("ios.services.browser_key.title", defaultValue: "A key for the browser", table: "Services",
              comment: "Title of the step before connecting an assistant, on a hub whose key only this app holds: the browser needs a passkey of its own.")
    }

    static var browserKeyText: LocalizedStringResource {
        .init("ios.services.browser_key.text",
              defaultValue: "ChatGPT and Claude ask you to sign in to the hub in a browser, and the key this app holds works only inside the app, so first add a passkey the browser can use.",
              table: "Services", comment: "The one sentence of the browser-key step: why a second passkey is needed before connecting an assistant.")
    }

    static var browserKeyAction: LocalizedStringResource {
        .init("ios.services.browser_key.action", defaultValue: "Add a key for the browser", table: "Services",
              comment: "Button of the browser-key step: opens a one-time sign-in link in the system's sign-in sheet, which saves a passkey in Passwords.")
    }
}

// MARK: C4 ChatGPT's sheet (the same words as the web's `connect.chatgpt.sheet.*`)

extension L.Services {
    static var chatGPTSheetTitle: LocalizedStringResource {
        .init("connect.chatgpt.sheet.title", defaultValue: "Connect in ChatGPT", table: "Services",
              comment: "Title of the sheet that shows how to add the service in ChatGPT. ChatGPT is a brand.")
    }

    static var chatGPTSheetLead: LocalizedStringResource {
        .init("connect.chatgpt.sheet.lead", defaultValue: "ChatGPT adds connectors only on its website, not in its app.",
              table: "Services", comment: "The sheet's one lead sentence: why the person has to go to ChatGPT's website. ChatGPT is a brand.")
    }

    static var chatGPTSheetStep1: LocalizedStringResource {
        .init("connect.chatgpt.sheet.step1", defaultValue: "On a computer, open chatgpt.com in a browser and sign in.",
              table: "Services", comment: "Step 1 of 3 in the ChatGPT sheet. chatgpt.com is a web address shown as plain text: keep it as it is.")
    }

    static var chatGPTSheetStep2: LocalizedStringResource {
        .init("connect.chatgpt.sheet.step2",
              defaultValue: "Open Plugins, press “+” and choose “Add custom MCP server”. Paste this address as the server URL:",
              table: "Services",
              comment: "Step 2 of 3 in the ChatGPT sheet; the service's address is shown right under it. «Plugins», «+» and «Add custom MCP server» are the English names of ChatGPT's own menu: keep them in English inside the quotation marks.")
    }

    static var chatGPTSheetStep3: LocalizedStringResource {
        .init("connect.chatgpt.sheet.step3",
              defaultValue: "When ChatGPT opens your hub's page, sign in with your passkey and approve.",
              table: "Services", comment: "Step 3 of 3 in the ChatGPT sheet. ChatGPT is a brand.")
    }

    static var chatGPTSheetDone: LocalizedStringResource {
        .init("common.done", defaultValue: "Done", table: "Services",
              comment: "Button: closes the ChatGPT sheet. Short.")
    }

    static var chatGPTSheetShare: LocalizedStringResource {
        .init("connect.chatgpt.sheet.share", defaultValue: "Share", table: "Services",
              comment: "Button of the ChatGPT sheet: shares the service's address (to send it to a computer). Short.")
    }
}

// MARK: A service's screen and the collapsible connect section

extension L.Services {
    static var open: LocalizedStringResource {
        .init("ios.services.open", defaultValue: "Open", table: "Services",
              comment: "Button on a service's page that opens the service's own screen (the list its tab shows). Short.")
    }

    static var pin: LocalizedStringResource {
        .init("ios.services.pin", defaultValue: "Show in tab bar", table: "Services",
              comment: "Switch on a service's page: puts the service's screen in the person's tab bar at the bottom of the app. Short.")
    }

    static var pinFooter: LocalizedStringResource {
        .init("ios.services.pin.footer",
              defaultValue: "Adds this service to your tab bar, for you only. You can always open it from here.",
              table: "Services", comment: "Under the Show in tab bar switch.")
    }

    static var connectTitle: LocalizedStringResource {
        .init("ios.services.connect.title", defaultValue: "Connect to an assistant", table: "Services",
              comment: "Title of the collapsible section of a service's page that holds its address, the ChatGPT and Claude buttons and the connections.")
    }

    static var connectNone: LocalizedStringResource {
        .init("ios.services.connect.none", defaultValue: "Not connected", table: "Services",
              comment: "Under the connect section's title: the person has not connected the service to any assistant. Short.")
    }

    static func connectSome(_ names: String) -> LocalizedStringResource {
        .init("ios.services.connect.some", defaultValue: "Connected: \(names)", table: "Services",
              comment: "Under the connect section's title: the assistants the person connected the service to. The placeholder is their names, e.g. ChatGPT, Claude; keep it as it is.")
    }
}
