import Foundation

// The words of the module tabs, in their own table `ModuleTabs.xcstrings`. What a module's document says is the
// module's own text and is never translated here.

extension L {
    /// The module tabs' words.
    enum Tabs {}
}

extension L.Tabs {
    static var fieldScanHint: LocalizedStringResource {
        .init("ios.tabs.field.scan.hint", defaultValue: "Point the camera at the QR code.", table: "ModuleTabs",
              comment: "The camera sheet that fills a form's field from a QR code (for example the code a computer shows to pair with the iPhone), under the viewfinder.")
    }

    static var fieldScanDenied: LocalizedStringResource {
        .init("ios.tabs.field.scan.denied",
              defaultValue: "Allow the camera in Settings to scan the code, or type the code in the field.",
              table: "ModuleTabs",
              comment: "The camera sheet of a form's field when the camera is not allowed or there is none: text under the title \"No access to the camera\".")
    }

    static var emptyTitle: LocalizedStringResource {
        .init("ios.tabs.empty.title", defaultValue: "Nothing here yet", table: "ModuleTabs",
              comment: "Title of a module's tab that has nothing to show, when the module sent no words of its own. Short.")
    }

    static var emptyText: LocalizedStringResource {
        .init("ios.tabs.empty.text", defaultValue: "When there is something to show, it appears here.",
              table: "ModuleTabs",
              comment: "Under the empty title of a module's tab that has nothing to show.")
    }

    static var linkTitle: LocalizedStringResource {
        .init("ios.tabs.link.title", defaultValue: "Open this link?", table: "ModuleTabs",
              comment: "Title of the question before a link from a module's tab opens in the browser.")
    }

    static func linkMessage(_ host: String) -> LocalizedStringResource {
        .init("ios.tabs.link.message", defaultValue: "This opens \(host) in your browser.", table: "ModuleTabs",
              comment: "Under the question before a link opens. The placeholder is the website's address, e.g. example.com; keep it as it is.")
    }

    static var linkOpen: LocalizedStringResource {
        .init("ios.tabs.link.open", defaultValue: "Open", table: "ModuleTabs",
              comment: "Button that opens a link in the browser. Short.")
    }

    static var linkHint: LocalizedStringResource {
        .init("ios.tabs.link.hint", defaultValue: "Opens a link", table: "ModuleTabs",
              comment: "VoiceOver hint of a row of a module's tab that opens a website. Short.")
    }

    static var rowMore: LocalizedStringResource {
        .init("ios.tabs.row.more", defaultValue: "More actions", table: "ModuleTabs",
              comment: "VoiceOver label (and name) of the small ellipsis button at the end of a row of a module's screen that has actions: it opens a menu of them. VoiceOver adds the row's title after it. Short.")
    }

    static var peopleWord: LocalizedStringResource {
        .init("ios.tabs.people.word", defaultValue: "people", table: "ModuleTabs",
              comment: "The word after a number on a list row when three or more people share it, e.g. \"3 people\". A short noun or abbreviation that does not change with the number (like \"чел.\" in Russian). Lower case where the language does that.")
    }

    static func rowFor(_ names: String) -> LocalizedStringResource {
        .init("ios.tabs.row.for", defaultValue: "For \(names)", table: "ModuleTabs",
              comment: "VoiceOver, spoken at the end of a list row: who the row is for. The placeholder is a list of names such as \"Alice and Bella\"; keep it as it is. Short.")
    }

    static var rowPageHint: LocalizedStringResource {
        .init("ios.tabs.row.page.hint", defaultValue: "Opens the details", table: "ModuleTabs",
              comment: "VoiceOver hint of a list row that opens a page of its own with its details and actions. Short.")
    }

    static var emojiChange: LocalizedStringResource {
        .init("ios.tabs.form.emoji.change", defaultValue: "Choose emoji", table: "ModuleTabs",
              comment: "VoiceOver label of the square button at the top of a form that shows an emoji: it opens the emoji keyboard to pick another one. Short.")
    }

    static var formDatetimeChoose: LocalizedStringResource {
        .init("ios.tabs.form.datetime.choose", defaultValue: "Choose date and time", table: "ModuleTabs",
              comment: "Button in a module's form for a date-and-time field that is still empty: it shows a date and time picker. Short.")
    }

    static var formDatetimeClear: LocalizedStringResource {
        .init("ios.tabs.form.datetime.clear", defaultValue: "Clear date and time", table: "ModuleTabs",
              comment: "VoiceOver label of the button that empties an optional date-and-time field of a module's form. Short.")
    }

    static var updateTitle: LocalizedStringResource {
        .init("ios.tabs.form.update.title", defaultValue: "Update the app", table: "ModuleTabs",
              comment: "Title shown instead of a service's form that this version of the app cannot show. Short.")
    }

    static var updateText: LocalizedStringResource {
        .init("ios.tabs.form.update.text",
              defaultValue: "This form needs a newer version of the app. Update Family Hub in the App Store, then open it again.",
              table: "ModuleTabs",
              comment: "Under the title, instead of a service's form that this version of the app cannot show. Nothing was sent. Keep \"Family Hub\" and \"App Store\" as they are.")
    }

    static var deviceTitle: LocalizedStringResource {
        .init("ios.tabs.form.device.title", defaultValue: "Turn on Confirmations on this iPhone first",
              table: "ModuleTabs",
              comment: "Title shown instead of a service's form whose password only this iPhone can open: the person has to turn on confirmations (Face ID keys) on this iPhone before filling it. Short.")
    }

    static var deviceText: LocalizedStringResource {
        .init("ios.tabs.form.device.text",
              defaultValue: "This form keeps a password that only this iPhone can open, after Face ID. Turn on Confirm on This iPhone under Notifications and calls, then come back here.",
              table: "ModuleTabs",
              comment: "Under the title. \"Confirm on This iPhone\" is the button on the \"Notifications and calls\" page; use the same words as there. Nothing was sent.")
    }

    static var deviceOpen: LocalizedStringResource {
        .init("ios.tabs.form.device.open", defaultValue: "Open Notifications and Calls", table: "ModuleTabs",
              comment: "Button under the text: opens the \"Notifications and calls\" page, where confirmations are turned on. Short.")
    }

    static var deviceHubTitle: LocalizedStringResource {
        .init("ios.tabs.form.device.hub.title", defaultValue: "This hub can't take this form yet", table: "ModuleTabs",
              comment: "Title shown instead of a service's form whose password only this iPhone could open, when the family's hub cannot take such forms. Short.")
    }

    static var deviceHubText: LocalizedStringResource {
        .init("ios.tabs.form.device.hub.text",
              defaultValue: "This form keeps a password that only this iPhone can open. For that the hub needs notifications turned on and a newer version. Ask whoever runs the hub.",
              table: "ModuleTabs",
              comment: "Under the title. Nothing was sent; the person cannot fix it on the iPhone.")
    }

    static var weakenedTitle: LocalizedStringResource {
        .init("ios.tabs.form.weakened.title", defaultValue: "This form changed", table: "ModuleTabs",
              comment: "Title shown instead of a service's form that no longer protects a password the way it did before on this iPhone. Short.")
    }

    static var weakenedText: LocalizedStringResource {
        .init("ios.tabs.form.weakened.text",
              defaultValue: "This form changed in a way that would expose your password, so nothing was sent. Contact whoever runs the hub.",
              table: "ModuleTabs",
              comment: "Under the title. A field that only this iPhone could open would now go to the hub or the service; the app refuses the form. Nothing was sent.")
    }

    static var pinsDroppedText: LocalizedStringResource {
        .init("ios.tabs.form.pins.dropped.text",
              defaultValue: "This form no longer checks the code you scan, so another device could be paired in its place. Nothing was sent. Contact whoever runs the hub.",
              table: "ModuleTabs",
              comment: "Under the title «This form changed». A pairing form (where the person scans or types the code a computer shows, to pair it with this iPhone) came back without the check this iPhone saw before; the app refuses the form. Nothing was sent.")
    }

    static var sealedDeviceLabel: LocalizedStringResource {
        .init("ios.tabs.form.sealed.device.label", defaultValue: "Sealed to this iPhone", table: "ModuleTabs",
              comment: "Spoken by VoiceOver for the small lock beside the label of a form field (e.g. a password) whose value is encrypted to this iPhone's own key: neither the hub nor the service can read it. Short.")
    }

    static var fieldPromptPasswords: LocalizedStringResource {
        .init("ios.tabs.form.field.prompt.passwords", defaultValue: "Enter or pick from Passwords", table: "ModuleTabs",
              comment: "Grey placeholder inside an empty login, e-mail or password field of a form: the person can type it or pick a saved one with the keyboard's Passwords suggestion. Short.")
    }
}

// MARK: Previews, section pages and row menus (the hub UX polish)

extension L.Tabs {
    static func showAll(_ count: Int) -> LocalizedStringResource {
        .init("ios.tabs.section.show.all", defaultValue: "Show all (\(count))", table: "ModuleTabs",
              comment: "The last row of a section of a module's screen that shows only its first rows: it opens the section's own page with all of them. The placeholder is the number of all the rows; keep it and the brackets. Short.")
    }

    static var sectionNoMatches: LocalizedStringResource {
        .init("ios.tabs.section.search.none", defaultValue: "Nothing found", table: "ModuleTabs",
              comment: "A section's own page of a module's screen, searched: no row has the words typed in the search field. Short.")
    }

    static var rowMenuHint: LocalizedStringResource {
        .init("ios.tabs.row.menu.hint", defaultValue: "Shows its actions", table: "ModuleTabs",
              comment: "VoiceOver hint of a list row of a module's screen whose tap opens a menu of what can be done with it. Short.")
    }
}

// MARK: The generic elements of the UI-0 interface (attention, search, QR, copy)

extension L.Tabs {
    static var attentionHeader: LocalizedStringResource {
        .init("ios.tabs.attention.header", defaultValue: "Waiting for you", table: "ModuleTabs",
              comment: "Header above a card at the top of a service's screen: something the person has to do now (for example solve a captcha the assistant cannot). The card itself is the service's words. Short.")
    }

    static var copied: LocalizedStringResource {
        .init("ios.tabs.copied", defaultValue: "Copied", table: "ModuleTabs",
              comment: "Short confirmation in a capsule after the app copied a text or a code to the clipboard. One word if possible.")
    }

    static var qrCopy: LocalizedStringResource {
        .init("ios.tabs.qr.copy", defaultValue: "Copy", table: "ModuleTabs",
              comment: "Button under a code shown on a service's page: copies the code to the clipboard. Beside «Show QR code»; both must fit side by side on a phone. Very short.")
    }

    static var qrShow: LocalizedStringResource {
        .init("ios.tabs.qr.show", defaultValue: "Show QR code", table: "ModuleTabs",
              comment: "Button under a code shown on a service's page: shows the same code as a QR code, for another device's camera. Beside «Copy»; both must fit side by side on a phone. Short.")
    }

    static var qrLabel: LocalizedStringResource {
        .init("ios.tabs.qr.label", defaultValue: "QR code", table: "ModuleTabs",
              comment: "VoiceOver label of a QR code drawn on a service's page. Short.")
    }

    static var search: LocalizedStringResource {
        .init("ios.tabs.search", defaultValue: "Search", table: "ModuleTabs",
              comment: "Placeholder of the search field on a section's own page of a service's screen, and the VoiceOver label of the magnifier in the section's header that opens it. Short.")
    }

    static func searchFound(_ found: Int, _ all: Int) -> LocalizedStringResource {
        .init("ios.tabs.search.found", defaultValue: "\(found) of \(all) found", table: "ModuleTabs",
              comment: "Under the list of a section's page while its search filters it, in place of the section's footer: how many rows match out of all, e.g. \"2 of 7 found\". Keep both numbers. Short.")
    }
}
