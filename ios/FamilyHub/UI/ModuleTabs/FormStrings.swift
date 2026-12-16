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
}
