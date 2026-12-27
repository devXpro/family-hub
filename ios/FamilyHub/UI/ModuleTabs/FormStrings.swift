import Foundation

// The words of the form sheets (a module's forms and the setup sheet), in their own table `Forms.xcstrings`. What a
// module's form says is the module's own text and is never translated here.

extension L {
    /// The form sheets' words.
    enum Forms {}
}

extension L.Forms {
    static var required: LocalizedStringResource {
        .init("ios.forms.placeholder.required", defaultValue: "Required", table: "Forms",
              comment: "Grey prompt inside an empty form field that must be filled. One word.")
    }

    static var optional: LocalizedStringResource {
        .init("ios.forms.placeholder.optional", defaultValue: "Optional", table: "Forms",
              comment: "Grey prompt inside an empty form field that may stay empty. One word.")
    }

    static var sealedFooter: LocalizedStringResource {
        .init("ios.forms.sealed.footer",
              defaultValue: "This stays only on this iPhone. Each use needs Face ID.", table: "Forms",
              comment: "Under the card of form fields (a login and a password, say) that are kept sealed on this iPhone only, never by the hub or the service; each use asks for Face ID. Next to a lock symbol.")
    }

    static var discardTitle: LocalizedStringResource {
        .init("ios.forms.discard.title", defaultValue: "Discard changes?", table: "Forms",
              comment: "Question when the person closes a form sheet in which they typed something. Short.")
    }

    static var discard: LocalizedStringResource {
        .init("ios.forms.discard.confirm", defaultValue: "Discard Changes", table: "Forms",
              comment: "Destructive button of the question \"Discard changes?\": closes the form and loses what was typed. Short.")
    }

    static var keepEditing: LocalizedStringResource {
        .init("ios.forms.discard.keep", defaultValue: "Keep Editing", table: "Forms",
              comment: "Button of the question \"Discard changes?\": goes back to the form. Short.")
    }

    static var scanTitle: LocalizedStringResource {
        .init("ios.forms.scan.title", defaultValue: "Point the camera at the QR code", table: "Forms",
              comment: "Bold line under the camera of a form that is filled by scanning a QR code (for example to connect a computer). Short, no full stop.")
    }

    static var scanManual: LocalizedStringResource {
        .init("ios.forms.scan.manual", defaultValue: "Enter the code manually", table: "Forms",
              comment: "Link under the camera: switches to typing the code instead of scanning it. Short.")
    }

    static var scanCamera: LocalizedStringResource {
        .init("ios.forms.scan.camera", defaultValue: "Scan the QR code", table: "Forms",
              comment: "Link under the code field: goes back to the camera to scan the code. Short.")
    }

    static var scanWrong: LocalizedStringResource {
        .init("ios.forms.scan.wrong", defaultValue: "That's not the right QR code", table: "Forms",
              comment: "A short hint over the camera for a second and a half, when the QR code it sees is not a code this form takes. Short.")
    }

    static var scanChecking: LocalizedStringResource {
        .init("ios.forms.scan.checking", defaultValue: "Checking the code…", table: "Forms",
              comment: "Over the camera while the scanned code is sent and checked. Short.")
    }

    static func scanCount(_ typed: Int, _ total: Int) -> LocalizedStringResource {
        .init("ios.forms.scan.count", defaultValue: "\(typed) of \(total)", table: "Forms",
              comment: "Under the field of a code typed by hand: how many of its characters are typed, e.g. \"12 of 16\". Keep both numbers.")
    }

    static var scanViewfinder: LocalizedStringResource {
        .init("ios.forms.scan.viewfinder", defaultValue: "Camera", table: "Forms",
              comment: "VoiceOver: the live camera picture that scans a QR code. One word.")
    }

    static var waiting: LocalizedStringResource {
        .init("ios.forms.waiting", defaultValue: "Waiting for the confirmation…", table: "Forms",
              comment: "In a form's sheet after it was sent, with a spinner, while the app waits a few seconds for the service's request to approve on this iPhone. Short.")
    }

    // MARK: The sealed prefill

    static func prefillReason(_ module: String) -> LocalizedStringResource {
        .init("ios.forms.prefill.reason", defaultValue: "Open saved data · \(module)", table: "Forms",
              comment: "Face ID prompt when an edit form opens the login (or other data) saved only on this iPhone, to fill its fields. Placeholder: the service's name as the hub shows it, e.g. \"Vault · vault\"; keep it after the dot.")
    }

    static var prefillFooter: LocalizedStringResource {
        .init("ios.forms.prefill.footer", defaultValue: "Opened with Face ID. Stored only on this iPhone.",
              table: "Forms",
              comment: "Under the card of fields filled from data saved only on this iPhone, after Face ID opened it. Next to a lock symbol.")
    }

    static var prefillUnchanged: LocalizedStringResource {
        .init("ios.forms.prefill.unchanged", defaultValue: "No changes", table: "Forms",
              comment: "Grey prompt inside an empty field (a login, a password) whose saved value could not be shown: left empty, the saved value stays as it is. Short.")
    }

    static var prefillCancel: LocalizedStringResource {
        .init("ios.forms.prefill.cancel", defaultValue: "The data wasn't opened. Empty fields stay unchanged.",
              table: "Forms",
              comment: "Under the card of saved fields when Face ID was cancelled: the fields stay empty, and empty ones keep the saved values.")
    }

    static var prefillOther: LocalizedStringResource {
        .init("ios.forms.prefill.other",
              defaultValue: "This data is saved on another device. Empty fields stay unchanged.", table: "Forms",
              comment: "Under the card of saved fields when the data was saved on another of the person's devices (an iPhone or an Android phone): only that device can open it; empty fields keep the saved values.")
    }

    static var prefillGone: LocalizedStringResource {
        .init("ios.forms.prefill.gone",
              defaultValue: "The saved data can no longer be opened. Enter it again or leave the fields empty.",
              table: "Forms",
              comment: "Under the card of saved fields when the key that saved them is gone (the iPhone was removed, its keys reset, Face ID set up again).")
    }

    static var prefillMismatch: LocalizedStringResource {
        .init("ios.forms.prefill.mismatch",
              defaultValue: "The saved data doesn't match this entry. Enter it again or leave the fields empty.",
              table: "Forms",
              comment: "Under the card of saved fields when the saved data was saved with another site or name than this entry shows now.")
    }

    static var prefillFail: LocalizedStringResource {
        .init("ios.forms.prefill.fail",
              defaultValue: "The saved data couldn't be opened. Empty fields stay unchanged.", table: "Forms",
              comment: "Under the card of saved fields when the saved data could not be opened (damaged, or not this iPhone's).")
    }

    static var prefillOpen: LocalizedStringResource {
        .init("ios.forms.prefill.open", defaultValue: "Open with Face ID", table: "Forms",
              comment: "Button in the card of saved fields after they were hidden again (the app went to the background, Face ID was cancelled): shows them after Face ID. Short.")
    }

    static var prefillFilled: LocalizedStringResource {
        .init("ios.forms.prefill.filled", defaultValue: "Filled from the saved data", table: "Forms",
              comment: "VoiceOver announcement when an edit form's fields were filled from the data saved on this iPhone. Short.")
    }

    static var prefillURLChanged: LocalizedStringResource {
        .init("ios.forms.prefill.url_changed", defaultValue: "The login and password will be entered on this site",
              table: "Forms",
              comment: "Under the address of an edited login, once the person changed it: the saved login and password will now be used on the new site. No full stop.")
    }

    static var sealedCovered: LocalizedStringResource {
        .init("ios.forms.sealed.covered", defaultValue: "Hidden", table: "Forms",
              comment: "VoiceOver: the card of saved fields is covered while the app is not in front or the screen is recorded. One word.")
    }
}
