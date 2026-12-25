import Foundation

// The words of the Family tab (IA §5). Keys are the web's i18n keys where the text is the same, `ios.*` for the
// app's own; the table is `Family.xcstrings`. Generated once from the web's English and Russian files, then edited by hand.

extension L {
    /// The Family tab's strings (table `Family`).
    enum Family {
        static var people: LocalizedStringResource {
            .init("account.people", defaultValue: "People", table: "Family",
              comment: "Section header in Family: the people of the family. Short.")
        }

        static var peopleFooterRecovery: LocalizedStringResource {
            .init("account.people.footer.recovery", defaultValue: "Tap a person to restore their access or remove them, an invite to revoke it.", table: "Family",
              comment: "Footer under the people list, for the family's owner when the hub can restore access.")
        }

        static var peopleFooter: LocalizedStringResource {
            .init("account.people.footer", defaultValue: "Tap a person or an invite to remove it.", table: "Family",
              comment: "Footer under the people list, for the family's owner.")
        }

        static func memberYou(_ name: String) -> LocalizedStringResource {
            .init("account.member.you", defaultValue: "\(name) (you)", table: "Family",
              comment: "A person's row: their own name marked as the viewer. Placeholder: the person's name.")
        }

        static func memberSince(_ date: String) -> LocalizedStringResource {
            .init("account.member.since", defaultValue: "since \(date)", table: "Family",
              comment: "A person's row: since when they are in the family. Placeholder: a date.")
        }

        static func inviteUntil(_ time: String) -> LocalizedStringResource {
            .init("account.invite.until", defaultValue: "Invite · expires \(time)", table: "Family",
              comment: "An open invite's row subtitle. Placeholder: a relative time such as \"in 20 hr\".")
        }

        static func recoveryUntil(_ time: String) -> LocalizedStringResource {
            .init("recovery.until", defaultValue: "Recovery link · expires \(time)", table: "Family",
              comment: "A person's row subtitle while a recovery link made for them is live. Placeholder: a relative time.")
        }

        static var invite: LocalizedStringResource {
            .init("account.invite", defaultValue: "Invite to the family", table: "Family",
              comment: "Row in Family that invites someone into the family.")
        }

        static var inviteRevoke: LocalizedStringResource {
            .init("account.invite.revoke", defaultValue: "Revoke", table: "Family",
              comment: "Button: withdraws an invite or a link so that it stops working. Short.")
        }

        static func inviteRevokeConfirm(_ name: String) -> LocalizedStringResource {
            .init("account.invite.revoke.confirm", defaultValue: "Revoke \(name)'s invite?", table: "Family",
              comment: "Dialog title before revoking an invite. Placeholder: the invited person's name.")
        }

        static var inviteRevokeText: LocalizedStringResource {
            .init("account.invite.revoke.text", defaultValue: "The link will stop working.", table: "Family",
              comment: "Dialog text under the revoke title.")
        }

        static var inviteRevoked: LocalizedStringResource {
            .init("account.invite.revoked", defaultValue: "Invite revoked", table: "Family",
              comment: "Short confirmation after an invite was revoked.")
        }

        static var security: LocalizedStringResource {
            .init("account.security", defaultValue: "Sign-in", table: "Family",
              comment: "Section header in Family: how the person signs in. Short.")
        }

        static var languageAndAppearance: LocalizedStringResource {
            .init("account.appearance", defaultValue: "Language and appearance", table: "Family",
              comment: "Section header in Family: language and appearance. Short.")
        }

        static var about: LocalizedStringResource {
            .init("ios.about.title", defaultValue: "About", table: "Family",
              comment: "Section header at the bottom of Family: the app's privacy policy, support and version. Short.")
        }

        static var aboutPrivacy: LocalizedStringResource {
            .init("ios.about.privacy", defaultValue: "Privacy Policy", table: "Family",
              comment: "Row in About: opens the app's privacy policy page in Safari. Short.")
        }

        static var aboutSupport: LocalizedStringResource {
            .init("ios.about.support", defaultValue: "Support", table: "Family",
              comment: "Row in About: opens the app's support page in Safari. Short.")
        }

        static var aboutVersion: LocalizedStringResource {
            .init("ios.about.version", defaultValue: "Version", table: "Family",
              comment: "Row in About: the app's version number shown on its right. Short.")
        }

        static var language: LocalizedStringResource {
            .init("language.title", defaultValue: "Language", table: "Family",
              comment: "Row: the app's language. Short.")
        }

        static var appearance: LocalizedStringResource {
            .init("appearance.title", defaultValue: "Appearance", table: "Family",
              comment: "Row and page title: light or dark appearance. Short.")
        }

        static var appearanceSystem: LocalizedStringResource {
            .init("appearance.system", defaultValue: "Match system", table: "Family",
              comment: "Appearance choice: follow the iPhone's setting.")
        }

        static var appearanceLight: LocalizedStringResource {
            .init("appearance.light", defaultValue: "Light", table: "Family",
              comment: "Appearance choice: always light.")
        }

        static var appearanceDark: LocalizedStringResource {
            .init("appearance.dark", defaultValue: "Dark", table: "Family",
              comment: "Appearance choice: always dark.")
        }

        static var auditFamilyTitle: LocalizedStringResource {
            .init("audit.account.title", defaultValue: "Family log", table: "Family",
              comment: "Title of the family's activity log, which the family's owner sees.")
        }

        static var auditMineTitle: LocalizedStringResource {
            .init("audit.mine.title", defaultValue: "My activity", table: "Family",
              comment: "Title of a member's own activity log.")
        }

        static var auditHubTitle: LocalizedStringResource {
            .init("audit.admin.title", defaultValue: "Hub log", table: "Family",
              comment: "Title of the hub administrator's log.")
        }

        static var delete: LocalizedStringResource {
            .init("account.delete", defaultValue: "Delete everything", table: "Family",
              comment: "Row and page title: deletes the whole family. Short.")
        }

        static func deleteFooter(_ family: String) -> LocalizedStringResource {
            .init("account.delete.footer", defaultValue: "Deletes the “\(family)” family, its people and all its data in the services.", table: "Family",
              comment: "Footer under the delete row. Placeholder: the family's name.")
        }

        static func pendingRecovery(_ name: String, _ time: String) -> LocalizedStringResource {
            .init("recovery.pending.text", defaultValue: "\(name) created a link to restore your access (until \(time)). If you didn't ask for it, tell \(name).", table: "Family",
              comment: "A banner: another person made a link that restores this person's access. Placeholders: who made it, the time it stops working.")
        }

        static var inviteTitle: LocalizedStringResource {
            .init("invite.title", defaultValue: "Invite", table: "Family",
              comment: "Title of the sheet that invites a person. Short.")
        }

        static var inviteName: LocalizedStringResource {
            .init("invite.name", defaultValue: "Their name", table: "Family",
              comment: "Field label: the invited person's name.")
        }

        static var inviteNameHint: LocalizedStringResource {
            .init("invite.name.hint", defaultValue: "This is how they'll appear in the family. They can change it when they join.", table: "Family",
              comment: "Hint under the invited person's name field.")
        }

        static var inviteCreate: LocalizedStringResource {
            .init("invite.create", defaultValue: "Create invite", table: "Family",
              comment: "Button: makes the invite link.")
        }

        static func inviteReady(_ name: String) -> LocalizedStringResource {
            .init("invite.ready", defaultValue: "Send the link: \(name) opens it on their phone. Or show the QR code.", table: "Family",
              comment: "Text above the invite's link and QR code. Placeholder: the invited person's name.")
        }

        static var inviteQR: LocalizedStringResource {
            .init("invite.qr", defaultValue: "Invite QR code", table: "Family",
              comment: "VoiceOver label of the invite's QR code.")
        }

        static var inviteLink: LocalizedStringResource {
            .init("invite.link", defaultValue: "Invite link", table: "Family",
              comment: "Label of the invite's link.")
        }

        static var share: LocalizedStringResource {
            .init("invite.share", defaultValue: "Share", table: "Family",
              comment: "Button: opens the share sheet with a link. Short.")
        }

        static func inviteShareText(_ family: String) -> LocalizedStringResource {
            .init("invite.share_text", defaultValue: "Join the “\(family)” family on Family Hub — it takes a minute.", table: "Family",
              comment: "The message that goes with the invite link when it is shared. Placeholder: the family's name.")
        }

        static func inviteFootnote(_ time: String) -> LocalizedStringResource {
            .init("invite.footnote", defaultValue: "Single-use link, valid until \(time).", table: "Family",
              comment: "Footnote under the invite link. Placeholder: the date and time the link stops working.")
        }

        static var done: LocalizedStringResource {
            .init("common.done", defaultValue: "Done", table: "Family",
              comment: "Button: finishes a task and closes its sheet. Short.")
        }

        static var save: LocalizedStringResource {
            .init("common.save", defaultValue: "Save", table: "Family",
              comment: "Button: saves a change. Short.")
        }

        static var saved: LocalizedStringResource {
            .init("common.saved", defaultValue: "Saved", table: "Family",
              comment: "Short confirmation after a change was saved.")
        }

        static var deleteButton: LocalizedStringResource {
            .init("common.delete", defaultValue: "Delete", table: "Family",
              comment: "Button: deletes the thing. Short.")
        }

        static var formRequired: LocalizedStringResource {
            .init("form.required", defaultValue: "Fill in this field", table: "Family",
              comment: "Error under an empty required field.")
        }

        static func linkLeft(_ time: String) -> LocalizedStringResource {
            .init("link.left", defaultValue: "Valid for \(time) more", table: "Family",
              comment: "Under a one-time link's QR code: how long it still works. Placeholder: a duration such as \"23 hr 59 min\".")
        }

        static var linkExpired: LocalizedStringResource {
            .init("link.expired", defaultValue: "The link has expired", table: "Family",
              comment: "Under a one-time link's QR code: it no longer works.")
        }

        static var stepUpInvite: LocalizedStringResource {
            .init("stepup.action.invite", defaultValue: "invite someone", table: "Family",
              comment: "An action in lowercase after \"To ...\" in the Face ID reason: invite a person.")
        }

        static var stepUpInviteRevoke: LocalizedStringResource {
            .init("stepup.action.invite_revoke", defaultValue: "revoke an invite", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: revoke an invite.")
        }

        static var recoveryTitle: LocalizedStringResource {
            .init("recovery.title", defaultValue: "Restore access", table: "Family",
              comment: "Title of the sheet and the row that restores a person's access with a one-time link.")
        }

        static func recoveryRowFooter(_ name: String) -> LocalizedStringResource {
            .init("recovery.row.footer", defaultValue: "If \(name) lost every passkey, a one-time link gives the access back.", table: "Family",
              comment: "Footer under the restore-access row. Placeholder: the person's name.")
        }

        static func recoveryLiveRow(_ time: String, _ by: String) -> LocalizedStringResource {
            .init("recovery.live.row", defaultValue: "Expires \(time) · made by \(by)", table: "Family",
              comment: "A live recovery link's row subtitle. Placeholders: a relative time, the name of who made the link.")
        }

        static var recoveryLink: LocalizedStringResource {
            .init("recovery.link", defaultValue: "Recovery link", table: "Family",
              comment: "Label of a recovery link.")
        }

        static func recoveryRevokeLabel(_ name: String) -> LocalizedStringResource {
            .init("recovery.revoke.label", defaultValue: "Revoke the recovery link: \(name)", table: "Family",
              comment: "VoiceOver: revokes the recovery link of a person. Placeholder: the person's name.")
        }

        static var memberRemove: LocalizedStringResource {
            .init("account.member.remove", defaultValue: "Remove from family", table: "Family",
              comment: "Button and dialog action: removes a person from the family.")
        }

        static func memberRemoveConfirm(_ name: String) -> LocalizedStringResource {
            .init("account.member.remove.confirm", defaultValue: "Remove \(name) from the family?", table: "Family",
              comment: "Dialog title before removing a person. Placeholder: the person's name.")
        }

        static func memberRemoveText(_ name: String) -> LocalizedStringResource {
            .init("account.member.remove.text", defaultValue: "\(name) won't be able to sign in, and their ChatGPT and Claude connections stop.", table: "Family",
              comment: "Dialog text before removing a person. Placeholder: the person's name.")
        }

        static func memberRemoved(_ name: String) -> LocalizedStringResource {
            .init("account.member.removed", defaultValue: "\(name) is no longer in the family", table: "Family",
              comment: "Short confirmation after a person was removed. Placeholder: their name.")
        }

        static func stepUpRemoveMember(_ name: String) -> LocalizedStringResource {
            .init("stepup.action.remove_member", defaultValue: "remove \(name) from the family", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: remove a person from the family. Placeholder: their name.")
        }

        static func recoveryText(_ name: String) -> LocalizedStringResource {
            .init("recovery.text", defaultValue: "\(name) gets a new sign-in link. When it's opened:", table: "Family",
              comment: "Text above the list of what a recovery link does. Placeholder: the person's name.")
        }

        static var recoveryOnce: LocalizedStringResource {
            .init("recovery.consequence.once", defaultValue: "The link works once, for 24 hours. A new link replaces the previous one.", table: "Family",
              comment: "One of the consequences of a recovery link: it works once and for 24 hours.")
        }

        static func recoveryHand(_ name: String) -> LocalizedStringResource {
            .init("recovery.consequence.hand", defaultValue: "Hand it over in person: whoever opens it signs in as \(name).", table: "Family",
              comment: "One of the consequences of a recovery link: hand it over in person. Placeholder: the person's name.")
        }

        static func recoveryLive(_ time: String, _ by: String) -> LocalizedStringResource {
            .init("recovery.live", defaultValue: "A link is waiting already: it expires \(time), made by \(by). A new one replaces it.", table: "Family",
              comment: "Explains that a recovery link is already waiting. Placeholders: a relative time, the name of who made it.")
        }

        static var recoveryCreate: LocalizedStringResource {
            .init("recovery.create", defaultValue: "Create a recovery link", table: "Family",
              comment: "Button: makes a recovery link.")
        }

        static var recoveryReplace: LocalizedStringResource {
            .init("recovery.replace", defaultValue: "Create a new link", table: "Family",
              comment: "Button: makes a new recovery link that replaces the one waiting.")
        }

        static var recoveryRevoke: LocalizedStringResource {
            .init("recovery.revoke", defaultValue: "Revoke the link", table: "Family",
              comment: "Button: revokes the recovery link.")
        }

        static var recoveryRevoked: LocalizedStringResource {
            .init("recovery.revoked", defaultValue: "Recovery link revoked", table: "Family",
              comment: "Short confirmation after a recovery link was revoked.")
        }

        static func recoveryReady(_ name: String) -> LocalizedStringResource {
            .init("recovery.ready", defaultValue: "Hand the link over in person or show the QR code: \(name) opens it on their own device.", table: "Family",
              comment: "Text above the recovery link and its QR code. Placeholder: the person's name.")
        }

        static func recoveryShareText(_ name: String) -> LocalizedStringResource {
            .init("recovery.share_text", defaultValue: "\(name), here is your link to sign in again. It works once.", table: "Family",
              comment: "The message that goes with the recovery link when it is shared. Placeholder: the person's name.")
        }

        static func recoveryFootnote(_ name: String) -> LocalizedStringResource {
            .init("recovery.footnote", defaultValue: "Single-use. Hand it over in person: whoever opens it signs in as \(name).", table: "Family",
              comment: "Footnote under the recovery link. Placeholder: the person's name.")
        }

        static var recoveryQR: LocalizedStringResource {
            .init("recovery.qr", defaultValue: "Recovery link QR code", table: "Family",
              comment: "VoiceOver label of the recovery link's QR code.")
        }

        static func stepUpRecovery(_ name: String) -> LocalizedStringResource {
            .init("stepup.action.recovery", defaultValue: "restore access (\(name))", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: restore a person's access. Placeholder: their name.")
        }

        static var passkeys: LocalizedStringResource {
            .init("passkeys.title", defaultValue: "Passkeys", table: "Family",
              comment: "Row and page title: the person's sign-in keys (passkeys).")
        }

        static var passkeysFooter: LocalizedStringResource {
            .init("passkeys.footer", defaultValue: "A passkey is the Face ID or Touch ID of a device. Add one for every device you sign in from.", table: "Family",
              comment: "Footer under the list of passkeys.")
        }

        static func passkeyMeta(_ date: String, _ time: String) -> LocalizedStringResource {
            .init("passkeys.meta", defaultValue: "Created \(date) · used \(time)", table: "Family",
              comment: "A passkey's subtitle. Placeholders: the creation date, a relative time of the last use.")
        }

        static func passkeyMetaNew(_ date: String) -> LocalizedStringResource {
            .init("passkeys.meta_new", defaultValue: "Created \(date)", table: "Family",
              comment: "A passkey's subtitle when it was never used. Placeholder: the creation date.")
        }

        static var passkeyAdd: LocalizedStringResource {
            .init("passkeys.add", defaultValue: "Add a passkey", table: "Family",
              comment: "Button: adds a passkey for this device.")
        }

        static var passkeyAdded: LocalizedStringResource {
            .init("passkeys.added", defaultValue: "Passkey added", table: "Family",
              comment: "Short confirmation after a passkey was added.")
        }

        static var passkeyExists: LocalizedStringResource {
            .init("passkeys.exists", defaultValue: "This device already has a passkey.", table: "Family",
              comment: "This device already has a passkey for the hub.")
        }

        static var stepUpPasskeyAdd: LocalizedStringResource {
            .init("stepup.action.passkey_add", defaultValue: "add a passkey", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: add a passkey.")
        }

        static var stepUpPasskeyRemove: LocalizedStringResource {
            .init("stepup.action.passkey_remove", defaultValue: "remove a passkey", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: remove a passkey.")
        }

        static var deviceLinkTitle: LocalizedStringResource {
            .init("device.link.title", defaultValue: "Connect a device", table: "Family",
              comment: "Title of the sheet and the button that connects another device with a one-time link.")
        }

        static var deviceLinkFooter: LocalizedStringResource {
            .init("device.link.footer", defaultValue: "Another phone, tablet, computer or the app: open a one-time link or QR code there.", table: "Family",
              comment: "Footer under the connect-a-device button.")
        }

        static var deviceLinkPending: LocalizedStringResource {
            .init("device.link.pending", defaultValue: "Waiting to be opened", table: "Family",
              comment: "Section header: device links that are waiting to be opened.")
        }

        static var deviceLinkPendingFooter: LocalizedStringResource {
            .init("device.link.pending.footer", defaultValue: "Revoke a link you sent by mistake or no longer need.", table: "Family",
              comment: "Footer under the waiting device links.")
        }

        static var deviceLinkRow: LocalizedStringResource {
            .init("device.link.row", defaultValue: "Device link", table: "Family",
              comment: "Row title of a waiting device link.")
        }

        static func deviceLinkUntil(_ time: String) -> LocalizedStringResource {
            .init("device.link.until", defaultValue: "Expires \(time)", table: "Family",
              comment: "A waiting device link's subtitle. Placeholder: a relative time.")
        }

        static func deviceLinkRevokeLabel(_ time: String) -> LocalizedStringResource {
            .init("device.link.revoke.label", defaultValue: "Revoke the device link that expires \(time)", table: "Family",
              comment: "VoiceOver: revokes a waiting device link. Placeholder: a relative time.")
        }

        static var deviceLinkRevoked: LocalizedStringResource {
            .init("device.link.revoked", defaultValue: "Device link revoked", table: "Family",
              comment: "Short confirmation after a device link was revoked.")
        }

        static var deviceLinkText: LocalizedStringResource {
            .init("device.link.text", defaultValue: "Scan the code with the other device's camera, or open the link there.", table: "Family",
              comment: "Text above the device link's QR code.")
        }

        static func deviceLinkFootnote(_ name: String) -> LocalizedStringResource {
            .init("device.link.footnote", defaultValue: "Single-use: whoever opens it signs in as \(name). Don't send it to anyone else.", table: "Family",
              comment: "Footnote under the device link. Placeholder: the person's name.")
        }

        static var deviceLinkShareText: LocalizedStringResource {
            .init("device.link.share_text", defaultValue: "Open this link on the device you want to connect. It works once.", table: "Family",
              comment: "The message that goes with the device link when it is shared.")
        }

        static var deviceLinkQR: LocalizedStringResource {
            .init("device.link.qr", defaultValue: "Device link QR code", table: "Family",
              comment: "VoiceOver label of the device link's QR code.")
        }

        static var deviceLinkLink: LocalizedStringResource {
            .init("device.link.link", defaultValue: "Device link", table: "Family",
              comment: "Label of the device link.")
        }

        static var deviceLinkMaking: LocalizedStringResource {
            .init("device.link.making", defaultValue: "Creating the link…", table: "Family",
              comment: "Shown while the device link is being made.")
        }

        static var deviceLinkNew: LocalizedStringResource {
            .init("device.link.new", defaultValue: "Create a new one", table: "Family",
              comment: "Button: makes another device link after the first expired.")
        }

        static var deviceLinkLimit: LocalizedStringResource {
            .init("device.link.limit", defaultValue: "Five device links are waiting already. Revoke one of them first.", table: "Family",
              comment: "Error: five device links are already waiting.")
        }

        static var stepUpDeviceLink: LocalizedStringResource {
            .init("stepup.action.device_link", defaultValue: "connect a device", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: connect a device.")
        }

        static var passkeyName: LocalizedStringResource {
            .init("passkeys.name", defaultValue: "Name", table: "Family",
              comment: "Field label: the passkey's name.")
        }

        static var passkeyLast: LocalizedStringResource {
            .init("passkeys.last", defaultValue: "It's your only passkey — you can't sign in without it.", table: "Family",
              comment: "Footnote under the disabled delete button: it is the only passkey.")
        }

        static func passkeyRemoveConfirm(_ name: String) -> LocalizedStringResource {
            .init("passkeys.remove.confirm", defaultValue: "Remove the passkey “\(name)”? You won't be able to sign in with it.", table: "Family",
              comment: "Dialog title before removing a passkey. Placeholder: the passkey's name.")
        }

        static var passkeyRemoveText: LocalizedStringResource {
            .init("passkeys.remove.text", defaultValue: "Other devices you're signed in on will be signed out. This one stays signed in.", table: "Family",
              comment: "Dialog text before removing a passkey.")
        }

        static var passkeyRemoved: LocalizedStringResource {
            .init("passkeys.removed", defaultValue: "Passkey removed; other devices are signed out", table: "Family",
              comment: "Short confirmation after a passkey was removed.")
        }

        static var sessions: LocalizedStringResource {
            .init("sessions.list.title", defaultValue: "Where you're signed in", table: "Family",
              comment: "Row and page title: the devices and browsers the person is signed in on.")
        }

        static var sessionsFooter: LocalizedStringResource {
            .init("sessions.list.footer", defaultValue: "A lost phone, or you signed in on someone else's computer? Sign out there.", table: "Family",
              comment: "Footer under the list of sessions.")
        }

        static var sessionThis: LocalizedStringResource {
            .init("sessions.this", defaultValue: "This device", table: "Family",
              comment: "Marks this iPhone's own session in the list. Short.")
        }

        static func sessionSeen(_ time: String) -> LocalizedStringResource {
            .init("sessions.seen", defaultValue: "active \(time)", table: "Family",
              comment: "A session's subtitle: when it was last active. Placeholder: a relative time.")
        }

        static func sessionSince(_ date: String) -> LocalizedStringResource {
            .init("sessions.since", defaultValue: "since \(date)", table: "Family",
              comment: "A session's subtitle: since when. Placeholder: a date.")
        }

        static func sessionLabel(_ client: String, _ platform: String) -> LocalizedStringResource {
            .init("sessions.label", defaultValue: "\(client) on \(platform)", table: "Family",
              comment: "A session's title. Placeholders: the app or browser (\"Chrome\"), the device (\"Mac\").")
        }

        static var sessionKindApp: LocalizedStringResource {
            .init("sessions.kind.app", defaultValue: "App", table: "Family",
              comment: "A session of an app whose name is unknown. Short.")
        }

        static var sessionKindBrowser: LocalizedStringResource {
            .init("sessions.kind.browser", defaultValue: "Browser", table: "Family",
              comment: "A session of a browser whose name is unknown. Short.")
        }

        static var sessionSignOut: LocalizedStringResource {
            .init("sessions.signout", defaultValue: "Sign out", table: "Family",
              comment: "Button on a session: signs that device out. Short.")
        }

        static func sessionSignOutConfirm(_ label: String) -> LocalizedStringResource {
            .init("sessions.signout.confirm", defaultValue: "Sign out of “\(label)”?", table: "Family",
              comment: "Dialog title before signing a device out. Placeholder: the device's name.")
        }

        static var sessionSignOutText: LocalizedStringResource {
            .init("sessions.signout.text", defaultValue: "A passkey will be needed to sign in there again.", table: "Family",
              comment: "Dialog text before signing a device out.")
        }

        static func sessionSignOutDone(_ label: String) -> LocalizedStringResource {
            .init("sessions.signout.done", defaultValue: "Signed out of “\(label)”", table: "Family",
              comment: "Short confirmation after a device was signed out. Placeholder: the device's name.")
        }

        static func sessionSignOutLabel(_ label: String) -> LocalizedStringResource {
            .init("sessions.signout.label", defaultValue: "Sign out: \(label)", table: "Family",
              comment: "VoiceOver: signs a device out. Placeholder: the device's name.")
        }

        static var sessionsRevoke: LocalizedStringResource {
            .init("sessions.revoke", defaultValue: "Sign out other devices", table: "Family",
              comment: "Red row: signs out every other device.")
        }

        static var sessionsRevokeFooter: LocalizedStringResource {
            .init("sessions.revoke.footer", defaultValue: "Every other device signs out; your passkeys stay. Remove a passkey you no longer use on the Passkeys page.", table: "Family",
              comment: "Footer under the row that signs out every other device.")
        }

        static var sessionsConfirm: LocalizedStringResource {
            .init("sessions.confirm", defaultValue: "Sign out of all other devices?", table: "Family",
              comment: "Dialog title before signing out every other device.")
        }

        static var sessionsConfirmAction: LocalizedStringResource {
            .init("sessions.confirm.action", defaultValue: "Sign out", table: "Family",
              comment: "Dialog action that signs out every other device.")
        }

        static var sessionsConfirmText: LocalizedStringResource {
            .init("sessions.confirm.text", defaultValue: "This device stays signed in. The others will need a passkey to sign in again.", table: "Family",
              comment: "Dialog text before signing out every other device.")
        }

        static var sessionsDone: LocalizedStringResource {
            .init("sessions.done", defaultValue: "Other devices are signed out", table: "Family",
              comment: "Short confirmation after every other device was signed out.")
        }

        static var stepUpSessionRevoke: LocalizedStringResource {
            .init("stepup.action.session_revoke", defaultValue: "sign out on another device", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: sign out on another device.")
        }

        static var stepUpSessionsRevoke: LocalizedStringResource {
            .init("stepup.action.sessions_revoke", defaultValue: "sign out your other devices", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: sign out on all other devices.")
        }

        static var auditToday: LocalizedStringResource {
            .init("audit.today", defaultValue: "Today", table: "Family",
              comment: "Day header in the log. Short.")
        }

        static var auditYesterday: LocalizedStringResource {
            .init("audit.yesterday", defaultValue: "Yesterday", table: "Family",
              comment: "Day header in the log. Short.")
        }

        static var auditSystem: LocalizedStringResource {
            .init("audit.system", defaultValue: "System", table: "Family",
              comment: "Who did it, when the hub itself did. Short.")
        }

        static var auditMore: LocalizedStringResource {
            .init("audit.more", defaultValue: "Show more", table: "Family",
              comment: "Button: loads older entries of the log.")
        }

        static var auditMineIntro: LocalizedStringResource {
            .init("audit.mine.intro", defaultValue: "Only your own entries: what you did and what concerned you. The family's owner sees the whole log.", table: "Family",
              comment: "Text under the title of a member's own log.")
        }

        static var auditEmptyTitle: LocalizedStringResource {
            .init("audit.empty.title", defaultValue: "Nothing here yet", table: "Family",
              comment: "Title of the empty log.")
        }

        static var auditEmptyFamily: LocalizedStringResource {
            .init("audit.empty.account", defaultValue: "Sign-ins, connections and family changes will show up here.", table: "Family",
              comment: "Text of the empty family log.")
        }

        static var auditEmptyMine: LocalizedStringResource {
            .init("audit.empty.mine", defaultValue: "Your sign-ins and connections will show up here.", table: "Family",
              comment: "Text of a member's empty log.")
        }

        static var auditEmptyHub: LocalizedStringResource {
            .init("audit.empty.admin", defaultValue: "Module installs and other admin actions will show up here.", table: "Family",
              comment: "Text of the empty hub log.")
        }

        static var auditWho: LocalizedStringResource {
            .init("audit.who", defaultValue: "Who", table: "Family",
              comment: "Entry details: who did it. Short.")
        }

        static var auditWhen: LocalizedStringResource {
            .init("audit.when", defaultValue: "When", table: "Family",
              comment: "Entry details: when. Short.")
        }

        static var auditTarget: LocalizedStringResource {
            .init("audit.target", defaultValue: "Target", table: "Family",
              comment: "Entry details: what it concerned. Short.")
        }

        static var auditIP: LocalizedStringResource {
            .init("audit.ip", defaultValue: "IP address", table: "Family",
              comment: "Entry details: the IP address. Short.")
        }

        static var auditEvent: LocalizedStringResource {
            .init("audit.action", defaultValue: "Event", table: "Family",
              comment: "Entry details: the technical name of the event. Short.")
        }

        static var auditDetails: LocalizedStringResource {
            .init("audit.detail", defaultValue: "Details", table: "Family",
              comment: "Entry details: section header of the extra facts.")
        }

        static func deleteTitle(_ family: String) -> LocalizedStringResource {
            .init("delete.title", defaultValue: "The “\(family)” family will be gone entirely", table: "Family",
              comment: "Title of the warning on the delete-everything page. Placeholder: the family's name.")
        }

        static var deleteText: LocalizedStringResource {
            .init("delete.text", defaultValue: "Every person and their passkeys, the ChatGPT and Claude connections and all the family's data in the services are deleted. This can't be undone.", table: "Family",
              comment: "Text of the warning on the delete-everything page.")
        }

        static var deleteSuperadmin: LocalizedStringResource {
            .init("delete.superadmin", defaultValue: "You run the hub: after this, only a new setup link from the server (`hub admin setup-link`) gives you the admin back.", table: "Family",
              comment: "Extra warning for the hub's administrator. Keep the command in code font as it is.")
        }

        static var deleteModules: LocalizedStringResource {
            .init("delete.modules", defaultValue: "These services erase the family’s data", table: "Family",
              comment: "Section header: the services whose data is erased.")
        }

        static var deleteModuleData: LocalizedStringResource {
            .init("delete.module_data", defaultValue: "All the family's data in this service", table: "Family",
              comment: "Subtitle of a service: all the family's data in it goes.")
        }

        static func deleteType(_ family: String) -> LocalizedStringResource {
            .init("delete.type", defaultValue: "Type the family's name: \(family)", table: "Family",
              comment: "Label of the field where the owner types the family's name. Placeholder: the name.")
        }

        static var deleteConfirm: LocalizedStringResource {
            .init("delete.button", defaultValue: "Delete everything", table: "Family",
              comment: "The destructive button that deletes the family. Short.")
        }

        static var deleteFootnote: LocalizedStringResource {
            .init("delete.footnote", defaultValue: "You'll need Face ID or Touch ID.", table: "Family",
              comment: "Footnote under the delete button.")
        }

        static func deleteUpstream(_ module: String) -> LocalizedStringResource {
            .init("delete.upstream", defaultValue: "“\(module)” didn't answer. The family isn't deleted yet — try again.", table: "Family",
              comment: "Error: a service did not answer and the family is not deleted yet. Placeholder: the service's name.")
        }

        static func deleteNotDeployed(_ module: String) -> LocalizedStringResource {
            .init("delete.not_deployed", defaultValue: "“\(module)” isn't installed now, but it may still hold the family's data. The family isn't deleted yet: ask the hub's admin to erase that service's data or install it again, then try again.", table: "Family",
              comment: "Error: a service is not installed but may still hold the family's data. Placeholder: the service's name.")
        }

        static var stepUpDeleteAll: LocalizedStringResource {
            .init("stepup.action.delete_all", defaultValue: "delete everything", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: delete everything.")
        }

        static var farewellTitle: LocalizedStringResource {
            .init("delete.done.title", defaultValue: "Everything is deleted", table: "Family",
              comment: "Title of the farewell screen after the family was deleted.")
        }

        static var farewellText: LocalizedStringResource {
            .init("delete.done.text", defaultValue: "The family and its data are gone. Thank you for being with us.", table: "Family",
              comment: "Text of the farewell screen.")
        }

        // MARK: Delete my account

        static var leaveRow: LocalizedStringResource {
            .init("leave.row", defaultValue: "Delete my account", table: "Family",
              comment: "Row in Family, after Sign out: opens the sheet that deletes the person's own account. Short.")
        }

        static func leaveFooter(_ family: String) -> LocalizedStringResource {
            .init("leave.footer", defaultValue: "Removes you from the “\(family)” family. The family and its data stay.", table: "Family",
              comment: "Footer under the delete-my-account row. Placeholder: the family's name (quoted by the translation).")
        }

        static func leaveHeadline(_ family: String) -> LocalizedStringResource {
            .init("leave.headline", defaultValue: "You'll leave the “\(family)” family", table: "Family",
              comment: "Title of the warning in the delete-my-account sheet. Placeholder: the family's name (quoted by the translation).")
        }

        static var leaveText: LocalizedStringResource {
            .init("leave.text", defaultValue: "Your passkeys, your sign-ins on every device and your ChatGPT and Claude connections are deleted. The family and its data stay. To come back, you'll need a new invite.", table: "Family",
              comment: "Text of the warning in the delete-my-account sheet: what goes (passkeys, sign-ins, connections) and what stays.")
        }

        static func leaveType(_ name: String) -> LocalizedStringResource {
            .init("leave.type", defaultValue: "Type your name: \(name)", table: "Family",
              comment: "Label of the field where the person types their own name. Placeholder: the person's name.")
        }

        static var leaveButton: LocalizedStringResource {
            .init("leave.button", defaultValue: "Delete my account", table: "Family",
              comment: "The destructive button that deletes the person's own account. Short.")
        }

        static func leaveLastOwner(_ family: String) -> LocalizedStringResource {
            .init("leave.last_owner", defaultValue: "You're the last owner of the “\(family)” family, and a family can't stay without an owner. To leave, delete the whole family with “Delete everything”.", table: "Family",
              comment: "Explanation shown instead of the delete-my-account form to the family's last owner. Placeholder: the family's name (quoted by the translation). The button \"Delete everything\" is the delete-family button.")
        }

        static var leaveSuperadmin: LocalizedStringResource {
            .init("leave.superadmin", defaultValue: "You run this hub. Your access is managed on the server, so your account can't be deleted here.", table: "Family",
              comment: "Explanation shown instead of the delete-my-account form to the hub's administrator: the operator manages the account on the server.")
        }

        static var leaveDoneTitle: LocalizedStringResource {
            .init("leave.done.title", defaultValue: "Your account is deleted", table: "Family",
              comment: "Title of the farewell screen after the person deleted their own account.")
        }

        static var leaveDoneText: LocalizedStringResource {
            .init("leave.done.text", defaultValue: "You're signed out, and the family carries on without you. Thank you for being with us.", table: "Family",
              comment: "Text of the farewell screen after the person deleted their own account.")
        }

        static var stepUpLeave: LocalizedStringResource {
            .init("stepup.action.leave", defaultValue: "delete your account", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: delete your account.")
        }

        static var noticeConnections: LocalizedStringResource {
            .init("recovery.notice.connections", defaultValue: "Your assistant connections", table: "Family",
              comment: "Header over the person's assistant connections in the access-restored notice.")
        }

        static var noticeConnectionsText: LocalizedStringResource {
            .init("recovery.notice.connections.text", defaultValue: "Connections stay after a restore, including any made by someone else while they had access. They stay until ended.", table: "Family",
              comment: "Text under the assistant connections in the access-restored notice.")
        }

        static var noticeDisconnectAll: LocalizedStringResource {
            .init("recovery.notice.disconnect_all", defaultValue: "Disconnect all", table: "Family",
              comment: "Button: disconnects every assistant of the person.")
        }

        static var noticeDisconnectAllConfirm: LocalizedStringResource {
            .init("recovery.notice.disconnect_all.confirm", defaultValue: "Disconnect all your assistants?", table: "Family",
              comment: "Dialog title before disconnecting every assistant.")
        }

        static var noticeDisconnectAllText: LocalizedStringResource {
            .init("recovery.notice.disconnect_all.text", defaultValue: "They lose access at once. You can connect them again at any time.", table: "Family",
              comment: "Dialog text before disconnecting every assistant.")
        }

        static var noticeDisconnected: LocalizedStringResource {
            .init("recovery.notice.disconnected", defaultValue: "All connections disconnected", table: "Family",
              comment: "Confirmation after every assistant was disconnected.")
        }

        static var stepUpDisconnectAll: LocalizedStringResource {
            .init("stepup.action.disconnect_all", defaultValue: "disconnect all your assistants", table: "Family",
              comment: "An action in lowercase, in the Face ID reason: disconnect all of the person's assistants.")
        }

        static func connectedOn(_ date: String) -> LocalizedStringResource {
            .init("connect.connected_on", defaultValue: "since \(date)", table: "Family",
              comment: "A connection's detail: since when it exists. Placeholder: a date.")
        }

        static var languageFooter: LocalizedStringResource {
            .init("ios.language.footer", defaultValue: "The app's language is chosen in the iPhone's Settings.", table: "Family",
              comment: "Footer under the language row in Family.")
        }

        static var passkeyRemoveApp: LocalizedStringResource {
            .init("ios.passkey.remove.app", defaultValue: "Every iPhone of yours loses this key. This one stays signed in until the session ends; a device link connects them again.", table: "Family",
              comment: "Extra dialog text when the passkey being removed is the key this app keeps for the hub.")
        }

        static var copyLink: LocalizedStringResource {
            .init("ios.link.copy", defaultValue: "Copy the link", table: "Family",
              comment: "VoiceOver hint of the row that holds a one-time link: tapping copies it.")
        }

        /// The log's words for an action; nil for an action this app does not know (it shows the action itself).
        static func auditAction(_ action: String) -> LocalizedStringResource? {
            switch action {
            case "account.create":
                .init("audit.action.account.create", defaultValue: "Family created", table: "Family",
                      comment: "The log's words for the event \"account.create\". Short.")
            case "account.delete":
                .init("audit.action.account.delete", defaultValue: "Family deleted", table: "Family",
                      comment: "The log's words for the event \"account.delete\". Short.")
            case "account.invite.create":
                .init("audit.action.account.invite.create", defaultValue: "Invite created", table: "Family",
                      comment: "The log's words for the event \"account.invite.create\". Short.")
            case "account.invite.revoke":
                .init("audit.action.account.invite.revoke", defaultValue: "Invite revoked", table: "Family",
                      comment: "The log's words for the event \"account.invite.revoke\". Short.")
            case "account.member.leave":
                .init("audit.action.account.member.leave", defaultValue: "Left the family", table: "Family",
                      comment: "The log's words for the event \"account.member.leave\". Short.")
            case "account.member.remove":
                .init("audit.action.account.member.remove", defaultValue: "Person removed", table: "Family",
                      comment: "The log's words for the event \"account.member.remove\". Short.")
            case "account.recovery.create":
                .init("audit.action.account.recovery.create", defaultValue: "Recovery link created", table: "Family",
                      comment: "The log's words for the event \"account.recovery.create\". Short.")
            case "account.recovery.revoke":
                .init("audit.action.account.recovery.revoke", defaultValue: "Recovery link revoked", table: "Family",
                      comment: "The log's words for the event \"account.recovery.revoke\". Short.")
            case "admin.issue-link":
                .init("audit.action.admin.issue-link", defaultValue: "Device link issued on the server", table: "Family",
                      comment: "The log's words for the event \"admin.issue-link\". Short.")
            case "admin.reset-access":
                .init("audit.action.admin.reset-access", defaultValue: "Admin access reset", table: "Family",
                      comment: "The log's words for the event \"admin.reset-access\". Short.")
            case "admin.setup-link":
                .init("audit.action.admin.setup-link", defaultValue: "Setup link created", table: "Family",
                      comment: "The log's words for the event \"admin.setup-link\". Short.")
            case "auth.device":
                .init("audit.action.auth.device", defaultValue: "Device connected", table: "Family",
                      comment: "The log's words for the event \"auth.device\". Short.")
            case "auth.device-link.create":
                .init("audit.action.auth.device-link.create", defaultValue: "Device link created", table: "Family",
                      comment: "The log's words for the event \"auth.device-link.create\". Short.")
            case "auth.device-link.revoke":
                .init("audit.action.auth.device-link.revoke", defaultValue: "Device link revoked", table: "Family",
                      comment: "The log's words for the event \"auth.device-link.revoke\". Short.")
            case "auth.join":
                .init("audit.action.auth.join", defaultValue: "Joined by invite", table: "Family",
                      comment: "The log's words for the event \"auth.join\". Short.")
            case "auth.login":
                .init("audit.action.auth.login", defaultValue: "Signed in", table: "Family",
                      comment: "The log's words for the event \"auth.login\". Short.")
            case "auth.login.fail":
                .init("audit.action.auth.login.fail", defaultValue: "Failed sign-in", table: "Family",
                      comment: "The log's words for the event \"auth.login.fail\". Short.")
            case "auth.logout":
                .init("audit.action.auth.logout", defaultValue: "Signed out", table: "Family",
                      comment: "The log's words for the event \"auth.logout\". Short.")
            case "auth.passkey.add":
                .init("audit.action.auth.passkey.add", defaultValue: "Passkey added", table: "Family",
                      comment: "The log's words for the event \"auth.passkey.add\". Short.")
            case "auth.passkey.delete":
                .init("audit.action.auth.passkey.delete", defaultValue: "Passkey removed", table: "Family",
                      comment: "The log's words for the event \"auth.passkey.delete\". Short.")
            case "auth.recover":
                .init("audit.action.auth.recover", defaultValue: "Access restored", table: "Family",
                      comment: "The log's words for the event \"auth.recover\". Short.")
            case "auth.register":
                .init("audit.action.auth.register", defaultValue: "Registered", table: "Family",
                      comment: "The log's words for the event \"auth.register\". Short.")
            case "auth.session.revoke":
                .init("audit.action.auth.session.revoke", defaultValue: "Signed out on a device", table: "Family",
                      comment: "The log's words for the event \"auth.session.revoke\". Short.")
            case "auth.sessions.revoke":
                .init("audit.action.auth.sessions.revoke", defaultValue: "Other devices signed out", table: "Family",
                      comment: "The log's words for the event \"auth.sessions.revoke\". Short.")
            case "auth.stepup":
                .init("audit.action.auth.stepup", defaultValue: "Identity confirmed", table: "Family",
                      comment: "The log's words for the event \"auth.stepup\". Short.")
            case "oauth.client.register":
                .init("audit.action.oauth.client.register", defaultValue: "Assistant registered", table: "Family",
                      comment: "The log's words for the event \"oauth.client.register\". Short.")
            case "oauth.grant.create":
                .init("audit.action.oauth.grant.create", defaultValue: "Assistant connected", table: "Family",
                      comment: "The log's words for the event \"oauth.grant.create\". Short.")
            case "oauth.grant.revoke":
                .init("audit.action.oauth.grant.revoke", defaultValue: "Assistant disconnected", table: "Family",
                      comment: "The log's words for the event \"oauth.grant.revoke\". Short.")
            case "oauth.refresh.reuse":
                .init("audit.action.oauth.refresh.reuse", defaultValue: "Old token reused — connection revoked", table: "Family",
                      comment: "The log's words for the event \"oauth.refresh.reuse\". Short.")
            case "account.legacy-key.revoke":
                .init("audit.action.account.legacy-key.revoke", defaultValue: "Site key revoked", table: "Family",
                      comment: "The log's words for the event \"account.legacy-key.revoke\". Short.")
            case "admin.legacy-key.import":
                .init("audit.action.admin.legacy-key.import", defaultValue: "Site key added", table: "Family",
                      comment: "The log's words for the event \"admin.legacy-key.import\". Short.")
            case "admin.legacy-key.revoke":
                .init("audit.action.admin.legacy-key.revoke", defaultValue: "Site key revoked", table: "Family",
                      comment: "The log's words for the event \"admin.legacy-key.revoke\". Short.")
            case "alerts.telegram":
                .init("audit.action.alerts.telegram", defaultValue: "Telegram settings changed", table: "Family",
                      comment: "The log's words for the event \"alerts.telegram\". Short.")
            case "resources.clean":
                .init("audit.action.resources.clean", defaultValue: "Disk space freed", table: "Family",
                      comment: "The log's words for the event \"resources.clean\": the superadmin freed disk space on the server (old build caches and images; the detail is the bytes freed). Short.")
            case "alerts.watched":
                .init("audit.action.alerts.watched", defaultValue: "Watched modules changed", table: "Family",
                      comment: "The log's words for the event \"alerts.watched\". Short.")
            case "bundle.update":
                .init("audit.action.bundle.update", defaultValue: "Contents of “All in one” changed", table: "Family",
                      comment: "The log's words for the event \"bundle.update\": a person changed which services their “All in one” connector holds (the detail lists the added and removed services). “All in one” is the connector's name: translate it as the Services tab does. Short.")
            case "bundle.left_out":
                .init("audit.action.bundle.left_out", defaultValue: "A service was left out of “All in one”", table: "Family",
                      comment: "The log's words for the event \"bundle.left_out\": the hub left a tool out of the “All in one” connector (a name clash or a too-large definition; the detail says why). “All in one” is the connector's name: translate it as the Services tab does. Short.")
            case "module.tools.added":
                .init("audit.action.module.tools.added", defaultValue: "The module gained new actions", table: "Family",
                      comment: "The log's words for the event \"module.tools.added\": a module update added tools that change things (the detail lists their names). Short.")
            case "module.consent.reset":
                .init("audit.action.module.consent.reset", defaultValue: "Connections reset after an update", table: "Family",
                      comment: "The log's words for the event \"module.consent.reset\". Short.")
            case "module.deploy":
                .init("audit.action.module.deploy", defaultValue: "Module deployed", table: "Family",
                      comment: "The log's words for the event \"module.deploy\". Short.")
            case "module.access":
                .init("audit.action.module.access", defaultValue: "Service access changed", table: "Family",
                      comment: "The log's words for the event \"module.access\": the owner changed who of the family may use a service. Short.")
            case "module.disable":
                .init("audit.action.module.disable", defaultValue: "Service switched off", table: "Family",
                      comment: "The log's words for the event \"module.disable\". Short.")
            case "module.enable":
                .init("audit.action.module.enable", defaultValue: "Service switched on", table: "Family",
                      comment: "The log's words for the event \"module.enable\". Short.")
            case "module.remove":
                .init("audit.action.module.remove", defaultValue: "Module removed", table: "Family",
                      comment: "The log's words for the event \"module.remove\". Short.")
            case "module.remove.done":
                .init("audit.action.module.remove.done", defaultValue: "Module data erased", table: "Family",
                      comment: "The log's words for the event \"module.remove.done\". Short.")
            case "module.remove.fail":
                .init("audit.action.module.remove.fail", defaultValue: "Module removal failed", table: "Family",
                      comment: "The log's words for the event \"module.remove.fail\". Short.")
            case "module.rollback":
                .init("audit.action.module.rollback", defaultValue: "Module rolled back", table: "Family",
                      comment: "The log's words for the event \"module.rollback\". Short.")
            case "module.secrets":
                .init("audit.action.module.secrets", defaultValue: "Module secrets changed", table: "Family",
                      comment: "The log's words for the event \"module.secrets\". Short.")
            case "module.setup":
                .init("audit.action.module.setup", defaultValue: "Service setup changed", table: "Family",
                      comment: "The log's words for the event \"module.setup\". Short.")
            case "module.start":
                .init("audit.action.module.start", defaultValue: "Module started", table: "Family",
                      comment: "The log's words for the event \"module.start\". Short.")
            case "module.stop":
                .init("audit.action.module.stop", defaultValue: "Module stopped", table: "Family",
                      comment: "The log's words for the event \"module.stop\". Short.")
            case "module.visibility":
                .init("audit.action.module.visibility", defaultValue: "Module access changed", table: "Family",
                      comment: "The log's words for the event \"module.visibility\". Short.")
            case "person.erase":
                .init("audit.action.person.erase", defaultValue: "Person's data erased from the services", table: "Family",
                      comment: "The log's words for the event \"person.erase\". Short.")
            case "person.erase.fail":
                .init("audit.action.person.erase.fail", defaultValue: "Erasing a person's data failed; retrying", table: "Family",
                      comment: "The log's words for the event \"person.erase.fail\". Short.")
            default:
                nil
            }
        }
    }
}
