import Foundation

// The words of confirmations: the sheet, the trust step, the pending banner, the section on «Notifications and calls»
// and «Trusted receivers». The table is `Confirm.xcstrings`; the notification's body (`push.confirm.body`) is read
// there by `AlertWords`, also from the Notification Service Extension.

extension L {
    /// Confirmations (table `Confirm`).
    enum Confirm {
        // MARK: The sheet

        static var title: LocalizedStringResource {
            .init("confirm.title", defaultValue: "Confirmation", table: "Confirm",
                  comment: "Navigation title of the confirmation sheet: a family service asks the person to approve something.")
        }

        static func from(_ module: String) -> LocalizedStringResource {
            .init("confirm.from", defaultValue: "Request from \(module)", table: "Confirm",
                  comment: "Small line above a confirmation's title: which service asks. Placeholder: the service's name as the hub knows it, e.g. \"Vault\", followed by its id. Write it so the name stays in its plain form (no case ending), e.g. Russian «Запрос: %@».")
        }

        static var code: LocalizedStringResource {
            .init("confirm.code", defaultValue: "Code", table: "Confirm",
                  comment: "Label above a short code shown large on the confirmation sheet, e.g. 4821.")
        }

        static var codeHint: LocalizedStringResource {
            .init("confirm.code.hint", defaultValue: "Check that it's the code you were shown where you asked.",
                  table: "Confirm",
                  comment: "Under the large code on the confirmation sheet: the person compares it with the code their assistant showed them.")
        }

        static func expiresIn(_ time: String) -> LocalizedStringResource {
            .init("confirm.expires", defaultValue: "Expires in \(time)", table: "Confirm",
                  comment: "Countdown on the confirmation sheet. Placeholder: minutes and seconds such as \"1:42\".")
        }

        static var expired: LocalizedStringResource {
            .init("confirm.expired", defaultValue: "This request has expired.", table: "Confirm",
                  comment: "The confirmation's time is up: it can no longer be approved.")
        }

        static var approve: LocalizedStringResource {
            .init("confirm.approve", defaultValue: "Approve", table: "Confirm",
                  comment: "Main button of the confirmation sheet: approve with Face ID. Short.")
        }

        static var deny: LocalizedStringResource {
            .init("confirm.deny", defaultValue: "Deny", table: "Confirm",
                  comment: "Button of the confirmation sheet: refuse the request. Short.")
        }

        static var close: LocalizedStringResource {
            .init("confirm.close", defaultValue: "Close", table: "Confirm",
                  comment: "Button that closes the confirmation sheet once it is decided. Short.")
        }

        static var receiver: LocalizedStringResource {
            .init("confirm.receiver", defaultValue: "Sent to", table: "Confirm",
                  comment: "Section header on the confirmation sheet: the device or program that will receive the approved data, e.g. \"Mac (Paseo)\".")
        }

        static var fingerprint: LocalizedStringResource {
            .init("confirm.fingerprint", defaultValue: "Fingerprint", table: "Confirm",
                  comment: "Label of a key's fingerprint: 16 letters and digits in four groups that the person compares, e.g. YWKM KTLR HZN7 PWC2.")
        }

        static var receiverNew: LocalizedStringResource {
            .init("confirm.receiver.new", defaultValue: "New: you'll be asked to trust it first.", table: "Confirm",
                  comment: "Under a receiver on the confirmation sheet when this iPhone has never trusted it.")
        }

        static var receiverUnknown: LocalizedStringResource {
            .init("confirm.receiver.unknown",
                  defaultValue: "This iPhone couldn't check whether you trust it. Approve to try again.",
                  table: "Confirm",
                  comment: "Under a receiver on the confirmation sheet when this iPhone could not read its list of trusted receivers.")
        }

        static func receiverPinned(_ date: String) -> LocalizedStringResource {
            .init("confirm.receiver.pinned", defaultValue: "Trusted since \(date)", table: "Confirm",
                  comment: "Under a receiver on the confirmation sheet. Placeholder: a date such as \"12 Dec 2026\".")
        }

        static var changedTitle: LocalizedStringResource {
            .init("confirm.changed.title", defaultValue: "The receiver's key has changed", table: "Confirm",
                  comment: "Warning on the confirmation sheet: a receiver this iPhone trusted shows another key now. Nothing was sent.")
        }

        static func changedText(_ name: String) -> LocalizedStringResource {
            .init("confirm.changed.text",
                  defaultValue: "\(name) now has another key than the one you trusted, so nothing was sent. If you didn't set it up again yourself, someone may be trying to get your data.",
                  table: "Confirm",
                  comment: "Text of the warning about a changed receiver key. Placeholder: the receiver's name, e.g. \"Mac (Paseo)\".")
        }

        static var badKey: LocalizedStringResource {
            .init("confirm.badkey", defaultValue: "The receiver's key could not be checked, so nothing was sent.",
                  table: "Confirm",
                  comment: "The receiver's temporary key is expired or not signed properly; the confirmation was refused.")
        }

        static var checked: LocalizedStringResource {
            .init("confirm.checked", defaultValue: "Checked on approval", table: "Confirm",
                  comment: "Section header on the confirmation sheet: values this iPhone checks against the saved data before it sends anything, e.g. \"site: https://login.example.com\".")
        }

        static var showInfo: LocalizedStringResource {
            .init("confirm.show.info", defaultValue: "The saved values show on this screen for a few seconds after you approve. Nothing is sent.",
                  table: "Confirm",
                  comment: "On the confirmation sheet of a request to look at saved data on this iPhone only.")
        }

        static func faceIDReason(_ title: String) -> LocalizedStringResource {
            .init("confirm.faceid", defaultValue: "Approve: \(title)", table: "Confirm",
                  comment: "Face ID prompt when approving a confirmation. Placeholder: the request's title, e.g. \"Log in to example.com?\".")
        }

        // MARK: Trust

        static func trustTitle(_ name: String) -> LocalizedStringResource {
            .init("confirm.trust.title", defaultValue: "Trust \(name)?", table: "Confirm",
                  comment: "Title of the step that asks the person to trust a receiver seen for the first time. Placeholder: its name, e.g. \"Mac (Paseo)\".")
        }

        static var trustText: LocalizedStringResource {
            .init("confirm.trust.text",
                  defaultValue: "Compare this fingerprint with the one the receiver shows. Trust it only if they match. This iPhone will then send to it only while its key stays the same.",
                  table: "Confirm",
                  comment: "Explanation in the trust step for a new receiver.")
        }

        static var trustSameNameTitle: LocalizedStringResource {
            .init("confirm.trust.samename.title", defaultValue: "You already trust a receiver with this name",
                  table: "Confirm",
                  comment: "Loud warning in the trust step: a receiver the person trusts for this service has the same name as the new one, so the new one may be posing as it.")
        }

        static func trustSameNameText(module: String, name: String, date: String,
                                      fingerprint: String) -> LocalizedStringResource {
            .init("confirm.trust.samename.text",
                  defaultValue: "\(module) already sends to \(name), which you trusted on \(date) with fingerprint \(fingerprint). This is a different receiver with another key.",
                  table: "Confirm",
                  comment: "Under the same-name warning in the trust step. Placeholders: the service's name (e.g. \"Vault\"), the trusted receiver's name (e.g. \"Mac (Paseo)\"), a date such as \"3 Dec 2026\", and a fingerprint such as \"YWKM KTLR HZN7 PWC2\".")
        }

        static func trustAnotherTitle(_ module: String) -> LocalizedStringResource {
            .init("confirm.trust.another.title", defaultValue: "\(module) already has a receiver you trust",
                  table: "Confirm",
                  comment: "Warning in the trust step: the service asks to send to a new receiver while the person already trusts another one for it. Placeholder: the service's name, e.g. \"Vault\".")
        }

        static var trustRepair: LocalizedStringResource {
            .init("confirm.trust.repair",
                  defaultValue: "A receiver that was set up again gets a new key and has to be trusted again. If you didn't just set one up yourself, someone may be trying to get your data: tap Don't Trust.",
                  table: "Confirm",
                  comment: "In the trust step's warning: why a new receiver can be expected (re-pairing), and what to do otherwise. «Don't Trust» is the button of the same step.")
        }

        static func trustTrusted(_ module: String) -> LocalizedStringResource {
            .init("confirm.trust.trusted", defaultValue: "Already trusted for \(module)", table: "Confirm",
                  comment: "Header above the receivers the person already trusts for this service, in the trust step of a new one. Placeholder: the service's name, e.g. \"Vault\".")
        }

        static var trust: LocalizedStringResource {
            .init("confirm.trust.yes", defaultValue: "Trust and Approve", table: "Confirm",
                  comment: "Button of the trust step: trust the new receiver and approve with Face ID. Short.")
        }

        static var distrust: LocalizedStringResource {
            .init("confirm.trust.no", defaultValue: "Don't Trust", table: "Confirm",
                  comment: "Button of the trust step: refuse the new receiver (the request is denied). Short.")
        }

        // MARK: Outcomes

        static var approved: LocalizedStringResource {
            .init("confirm.done.approved", defaultValue: "Approved", table: "Confirm",
                  comment: "The confirmation was approved and the hub took the answer.")
        }

        // MARK: Pairing a receiver

        static var pairHeader: LocalizedStringResource {
            .init("confirm.pair.header", defaultValue: "Pair with", table: "Confirm",
                  comment: "Section header on the confirmation sheet of a pairing: the device or program this iPhone is asked to trust, e.g. \"macbook-pro\". Short.")
        }

        static var pairMatch: LocalizedStringResource {
            .init("confirm.pair.match", defaultValue: "Matches the code you entered", table: "Confirm",
                  comment: "On the confirmation sheet of a pairing, with a check mark: the device's key is exactly the code the person scanned or typed on this iPhone a moment ago.")
        }

        static var pairMismatchTitle: LocalizedStringResource {
            .init("confirm.pair.mismatch.title", defaultValue: "This is not the code you entered", table: "Confirm",
                  comment: "Warning on the confirmation sheet of a pairing: the device's key is not the code the person scanned or typed on this iPhone. Approving is disabled.")
        }

        static var pairMismatchText: LocalizedStringResource {
            .init("confirm.pair.mismatch.text", defaultValue: "Deny it and start pairing again.", table: "Confirm",
                  comment: "Under «This is not the code you entered»: what to do.")
        }

        static func pairEnter(_ name: String) -> LocalizedStringResource {
            .init("confirm.pair.enter", defaultValue: "To approve, scan the code \(name) shows, or type it.",
                  table: "Confirm",
                  comment: "On the confirmation sheet of a pairing when no code was entered on this iPhone yet (the pairing was started from the web or another phone): the person scans the QR code the device shows, or types its 16-character code, before Approve works. Placeholder: the device's name, e.g. \"macbook-pro\".")
        }

        static var pairScan: LocalizedStringResource {
            .init("confirm.pair.scan", defaultValue: "Scan the Code", table: "Confirm",
                  comment: "Button on the confirmation sheet of a pairing: opens the camera to scan the QR code the device shows. Short.")
        }

        static var pairType: LocalizedStringResource {
            .init("confirm.pair.type", defaultValue: "Or type it", table: "Confirm",
                  comment: "Placeholder of the text field under «Scan the Code» on the confirmation sheet of a pairing: the person may type the device's 16-character code instead. Short.")
        }

        static func pairWrong(_ name: String) -> LocalizedStringResource {
            .init("confirm.pair.wrong", defaultValue: "This code doesn't match \(name)'s key. Check it, or deny.",
                  table: "Confirm",
                  comment: "Warning on the confirmation sheet of a pairing: the code the person just scanned or typed is not the key this request would trust; Approve stays disabled. Placeholder: the device's name, e.g. \"macbook-pro\".")
        }

        static var pairRepair: LocalizedStringResource {
            .init("confirm.pair.repair",
                  defaultValue: "A device that was set up again gets a new key and has to be paired again. If you didn't just set it up yourself, someone may be trying to get your data: tap Deny.",
                  table: "Confirm",
                  comment: "In the warning on a pairing's confirmation sheet: why a new device of a known name can be expected (set up again), and what to do otherwise. «Deny» is the button of the same sheet.")
        }

        static func pairReceives(_ name: String, module: String) -> LocalizedStringResource {
            .init("confirm.pair.receives", defaultValue: "\(name) will receive the data you approve in \(module).",
                  table: "Confirm",
                  comment: "One sentence on the confirmation sheet of a pairing: once paired, the device gets whatever the person approves in this service later (for a password vault: logins). Placeholders: the device's name (e.g. \"macbook-pro\") and the service's name (e.g. \"Vault · vault\").")
        }

        static func paired(_ name: String) -> LocalizedStringResource {
            .init("confirm.done.paired", defaultValue: "\(name) is paired with this iPhone.", table: "Confirm",
                  comment: "A pairing was approved: this iPhone trusts the device now. Placeholder: the device's name, e.g. \"macbook-pro\".")
        }

        static func sent(_ name: String) -> LocalizedStringResource {
            .init("confirm.done.sent", defaultValue: "Approved and sent to \(name).", table: "Confirm",
                  comment: "The confirmation was approved and the data sealed for its receiver. Placeholder: the receiver's name.")
        }

        static var denied: LocalizedStringResource {
            .init("confirm.done.denied", defaultValue: "Denied", table: "Confirm",
                  comment: "The person denied the confirmation.")
        }

        static var mismatch: LocalizedStringResource {
            .init("confirm.done.mismatch",
                  defaultValue: "The saved data doesn't match what the service named, so nothing was sent.",
                  table: "Confirm",
                  comment: "The saved data on this iPhone is for another site or item than the request said; refused.")
        }

        static var notOpened: LocalizedStringResource {
            .init("confirm.done.open", defaultValue: "This iPhone couldn't open the saved data. Fill in the form again.",
                  table: "Confirm",
                  comment: "The data saved for this request does not open on this iPhone; the person must enter it again.")
        }

        static var forgedTitle: LocalizedStringResource {
            .init("confirm.done.forged.title", defaultValue: "This data wasn't saved on this iPhone", table: "Confirm",
                  comment: "Title on the confirmation sheet after this iPhone refused a request: the saved data it names was not sealed on this iPhone (someone else made it). Nothing was opened or sent.")
        }

        static var forgedText: LocalizedStringResource {
            .init("confirm.done.forged.text",
                  defaultValue: "The request names data this iPhone didn't seal, so nothing was opened or sent. Someone may be trying to slip in data of their own, such as a login to an account that isn't yours.",
                  table: "Confirm",
                  comment: "Text under «This data wasn't saved on this iPhone»: the request names data this iPhone did not seal (it was made by someone else, e.g. a compromised server), so it was refused before anything was opened.")
        }

        static var tooLarge: LocalizedStringResource {
            .init("confirm.done.toolarge", defaultValue: "The data is too large to send.", table: "Confirm",
                  comment: "The approved data does not fit the limit of what can be sent; refused.")
        }

        static var decidedApproved: LocalizedStringResource {
            .init("confirm.decided.approved", defaultValue: "Already approved elsewhere.", table: "Confirm",
                  comment: "Another device or the web app approved this request first.")
        }

        static var decidedDenied: LocalizedStringResource {
            .init("confirm.decided.denied", defaultValue: "Already denied elsewhere.", table: "Confirm",
                  comment: "Another device or the web app denied this request first.")
        }

        static var settled: LocalizedStringResource {
            .init("confirm.settled", defaultValue: "This request is no longer open.", table: "Confirm",
                  comment: "The confirmation was decided, failed or ended before this iPhone could answer.")
        }

        static var noKeys: LocalizedStringResource {
            .init("confirm.nokeys", defaultValue: "Confirmations aren't turned on on this iPhone.", table: "Confirm",
                  comment: "This iPhone has no confirmation keys for this hub, so it can only deny.")
        }

        static var keysGone: LocalizedStringResource {
            .init("confirm.keysgone",
                  defaultValue: "Face ID changed, so this iPhone's confirmation keys no longer work. Turn confirmations on again in Family → Notifications and calls.",
                  table: "Confirm",
                  comment: "The Secure Enclave keys became unusable (Face ID was enrolled again). «Family» is the tab, «Notifications and calls» its row.")
        }

        static var notSent: LocalizedStringResource {
            .init("confirm.notsent",
                  defaultValue: "Something went wrong on this iPhone, so nothing was sent. Your confirmation keys are kept. Try again.",
                  table: "Confirm",
                  comment: "After Face ID, this iPhone failed on its own (e.g. its storage was locked for a moment); nothing was sent and nothing was lost.")
        }

        static var otherDevice: LocalizedStringResource {
            .init("confirm.otherdevice", defaultValue: "Only the device this request was sent to can approve it.",
                  table: "Confirm",
                  comment: "Opened from the banner on an iPhone the request was not sent to (it went to another of the person's devices, an iPhone or an Android phone): it can only deny.")
        }

        static var loadFailed: LocalizedStringResource {
            .init("confirm.loadfailed", defaultValue: "Couldn't load the request.", table: "Confirm",
                  comment: "The confirmation could not be fetched from the hub.")
        }

        static var retry: LocalizedStringResource {
            .init("confirm.retry", defaultValue: "Try Again", table: "Confirm",
                  comment: "Button: load the confirmation again. Short.")
        }

        static var sendFailed: LocalizedStringResource {
            .init("confirm.sendfailed", defaultValue: "The hub didn't take the answer.", table: "Confirm",
                  comment: "The answer to a confirmation could not be delivered to the hub.")
        }

        // MARK: Show

        static var showTitle: LocalizedStringResource {
            .init("confirm.show.title", defaultValue: "Visible for a few seconds", table: "Confirm",
                  comment: "Header above saved values shown on screen briefly after approval; they hide by themselves.")
        }

        static var hide: LocalizedStringResource {
            .init("confirm.show.hide", defaultValue: "Hide", table: "Confirm",
                  comment: "Button: hide the shown values now. Short.")
        }

        // MARK: The banner

        static var banner: LocalizedStringResource {
            .init("confirm.banner", defaultValue: "Waiting for your confirmation", table: "Confirm",
                  comment: "Banner at the top of the app: a service waits for the person to approve or deny something.")
        }

        // MARK: Settings

        static var section: LocalizedStringResource {
            .init("confirm.settings.header", defaultValue: "Confirmations", table: "Confirm",
                  comment: "Section header on «Notifications and calls»: approving services' requests on this iPhone with Face ID.")
        }

        static var turnOn: LocalizedStringResource {
            .init("confirm.settings.on", defaultValue: "Confirm on This iPhone", table: "Confirm",
                  comment: "Button: make this iPhone's confirmation keys (Face ID) and register them with the hub. Short.")
        }

        static var offFooter: LocalizedStringResource {
            .init("confirm.settings.footer.off",
                  defaultValue: "Services can ask you to approve an action here with Face ID. The keys for it never leave this iPhone.",
                  table: "Confirm",
                  comment: "Footer under «Confirm on This iPhone».")
        }

        static var needsPush: LocalizedStringResource {
            .init("confirm.settings.needspush", defaultValue: "Turn on notifications on this iPhone first.",
                  table: "Confirm",
                  comment: "Footer: confirmations need this iPhone to receive notifications from the hub.")
        }

        static var thisPhone: LocalizedStringResource {
            .init("confirm.settings.thisphone", defaultValue: "This iPhone", table: "Confirm",
                  comment: "Row title next to this iPhone's key fingerprint, e.g. \"This iPhone  B3DF 6SAX B3X2 OPHT\".")
        }

        static var onFooter: LocalizedStringResource {
            .init("confirm.settings.footer.on",
                  defaultValue: "The hub's web page shows the same fingerprint for this iPhone. A key you don't recognise there isn't yours.",
                  table: "Confirm",
                  comment: "Footer under this iPhone's key fingerprint.")
        }

        static var reset: LocalizedStringResource {
            .init("confirm.settings.reset", defaultValue: "Make New Keys", table: "Confirm",
                  comment: "Button: replace this iPhone's confirmation keys. Short.")
        }

        static var resetConfirm: LocalizedStringResource {
            .init("confirm.settings.reset.confirm", defaultValue: "Make new keys?", table: "Confirm",
                  comment: "Question before replacing this iPhone's confirmation keys.")
        }

        static var resetText: LocalizedStringResource {
            .init("confirm.settings.reset.text",
                  defaultValue: "Data saved for the old keys can't be opened any more: you'll fill in those forms again.",
                  table: "Confirm",
                  comment: "Explanation under «Make new keys?».")
        }

        static var enabled: LocalizedStringResource {
            .init("confirm.settings.enabled", defaultValue: "Confirmations are on", table: "Confirm",
                  comment: "Short success message after this iPhone's confirmation keys were made and registered.")
        }

        static var notRegistered: LocalizedStringResource {
            .init("confirm.settings.notregistered", defaultValue: "The hub didn't take this iPhone's keys. Try again later.",
                  table: "Confirm",
                  comment: "The keys were made but the hub does not list them for this iPhone.")
        }

        static var stepUpKeys: LocalizedStringResource {
            .init("confirm.stepup.keys", defaultValue: "register this iPhone's confirmation keys", table: "Confirm",
                  comment: "Completes «To …, confirm with Face ID» (the passkey step-up): the hub asks for it before it takes new confirmation keys for this iPhone. Lowercase.")
        }

        static var faceIDEnable: LocalizedStringResource {
            .init("confirm.faceid.enable", defaultValue: "Turn on confirmations on this iPhone", table: "Confirm",
                  comment: "Face ID prompt when this iPhone's confirmation keys are made.")
        }

        // MARK: Trusted receivers

        static var receivers: LocalizedStringResource {
            .init("confirm.receivers.title", defaultValue: "Trusted receivers", table: "Confirm",
                  comment: "Title of the row and page listing the receivers this iPhone trusts, per service, e.g. \"Mac (Paseo)\".")
        }

        static var receiversNone: LocalizedStringResource {
            .init("confirm.receivers.none",
                  defaultValue: "None yet. The first time a service sends something to a receiver, you're asked to trust it.",
                  table: "Confirm",
                  comment: "The trusted receivers page is empty.")
        }

        static func since(_ date: String) -> LocalizedStringResource {
            .init("confirm.receivers.since", defaultValue: "Since \(date)", table: "Confirm",
                  comment: "Under a trusted receiver: when it was trusted. Placeholder: a date such as \"12 Dec 2026\".")
        }

        static var forget: LocalizedStringResource {
            .init("confirm.receivers.forget", defaultValue: "Forget", table: "Confirm",
                  comment: "Button: stop trusting a receiver; it is asked about again next time. Short.")
        }

        static func forgetConfirm(_ name: String) -> LocalizedStringResource {
            .init("confirm.receivers.forget.confirm", defaultValue: "Forget \(name)?", table: "Confirm",
                  comment: "Question before forgetting a trusted receiver. Placeholder: its name.")
        }

        static var forgetText: LocalizedStringResource {
            .init("confirm.receivers.forget.text", defaultValue: "You'll be asked to trust it again the next time.",
                  table: "Confirm",
                  comment: "Explanation under «Forget …?».")
        }

        // MARK: In a form's sheet

        static var pairApprove: LocalizedStringResource {
            .init("confirm.pair.approve", defaultValue: "Connect", table: "Confirm",
                  comment: "The main button of a pairing's confirmation, with a Face ID symbol: connects the computer or program the person just scanned to this iPhone (one Face ID). Short.")
        }

        static func pairQuestion(_ name: String) -> LocalizedStringResource {
            .init("confirm.pair.question", defaultValue: "Connect “\(name)”?", table: "Confirm",
                  comment: "The question of a pairing's confirmation in the sheet that scanned its code, in large type over the service's own title: connect this computer or program to this iPhone? Placeholder: its name, e.g. \"macbook-pro\".")
        }

        static var pairMatchScanned: LocalizedStringResource {
            .init("confirm.pair.match.scanned", defaultValue: "Matches the scanned code", table: "Confirm",
                  comment: "On a pairing's confirmation, with a small check mark: the device's key is exactly the QR code the person scanned on this iPhone a moment ago. Short.")
        }

        static func connected(_ name: String) -> LocalizedStringResource {
            .init("confirm.done.connected", defaultValue: "\(name) is connected", table: "Confirm",
                  comment: "After a pairing was approved, under a large check mark, before the sheet closes by itself: the computer is connected now. Placeholder: its name, e.g. \"macbook-pro\". No full stop.")
        }

        static var done: LocalizedStringResource {
            .init("confirm.done.button", defaultValue: "Done", table: "Confirm",
                  comment: "Button under a finished pairing when VoiceOver is on (otherwise the sheet closes by itself). Short.")
        }

        // MARK: A mint: values this iPhone makes and saves

        static var mintHeader: LocalizedStringResource {
            .init("confirm.mint.header", defaultValue: "To save, sealed to this iPhone", table: "Confirm",
                  comment: "Section header on the confirmation sheet when a service asks this iPhone to create a new login (e.g. a password for a site the assistant signs up on): below it, the site, the login and the password this iPhone will make, which are saved encrypted to this iPhone's own key. Short.")
        }

        static var mintWebsite: LocalizedStringResource {
            .init("confirm.mint.website", defaultValue: "Website", table: "Confirm",
                  comment: "On the confirmation sheet of a new login, the name of the first line: the address of the site the login is for, e.g. \"https://example.com\". Shown when this iPhone does not know the service's own name for that field. One word, no full stop.")
        }

        static func mintMade(_ count: Int) -> LocalizedStringResource {
            .init("confirm.mint.made", defaultValue: "\(count) characters, made on this iPhone", table: "Confirm",
                  comment: "On the confirmation sheet of a new login, beside a field name such as \"password\": this iPhone will generate that value itself after Face ID, with this many characters; it is never shown. Placeholder: the number of characters, 8 to 64.")
        }

        static var rules: LocalizedStringResource {
            .init("confirm.done.rules", defaultValue: "This iPhone can't make a password that fits this site's rules.",
                  table: "Confirm",
                  comment: "A service asked this iPhone to create a new password, but the site's password rules (length, characters) cannot be met; nothing was made or sent.")
        }
    }
}
