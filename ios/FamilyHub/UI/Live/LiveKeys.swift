import HubKit
import SwiftUI
import UIKit

// The phone's keyboard for the page's own fields (JOY part 2): a hidden native text field takes the keyboard with the
// traits of the field the module reports (`focus`), and stays empty: each character it gets goes to the page at once as
// `text`, Backspace, return and the accessory's «⇥ Tab» as `key`. Nothing is kept on the phone, and a password field
// gets secure entry (no suggestions, no learning, no third-party keyboards). Autocorrect, capitals and spellcheck are
// off, so letters go one by one as they are typed.

/// The keyboard's traits for the page's field.
struct LiveKeyTraits: Equatable {
    var keyboard: UIKeyboardType = .default
    var returnKey: UIReturnKeyType = .default
    var content: UITextContentType?
    var secure = false

    /// The traits for the module's `focus` (nil: the keyboard raised by hand, plain text). The field's `inputmode`
    /// picks the keyboard before its kind does, as a browser's own keyboard would; a password is always secure.
    static func of(_ focus: LiveFocus?) -> LiveKeyTraits {
        guard let focus, focus.editable else { return LiveKeyTraits() }
        var t = LiveKeyTraits()
        t.keyboard = keyboard(mode: focus.mode) ?? keyboard(kind: focus.kind)
        t.returnKey = returnKey(focus.enter) ?? (focus.kind == .search ? .search : .default)
        if focus.kind == .password {
            t.secure = true
        } else if focus.otp {
            t.content = .oneTimeCode
        }
        return t
    }

    private static func keyboard(mode: String) -> UIKeyboardType? {
        switch mode {
        case "numeric": .numberPad
        case "decimal": .decimalPad
        case "tel": .phonePad
        case "email": .emailAddress
        case "url": .URL
        case "search": .webSearch
        case "text": .default
        default: nil
        }
    }

    private static func keyboard(kind: LiveFieldKind) -> UIKeyboardType {
        switch kind {
        case .email: .emailAddress
        case .tel: .phonePad
        case .number: .decimalPad
        case .url: .URL
        case .search: .webSearch
        case .text, .password, .textarea, .other: .default
        }
    }

    private static func returnKey(_ enter: String) -> UIReturnKeyType? {
        switch enter {
        case "done": .done
        case "go": .go
        case "next": .next
        case "search": .search
        case "send": .send
        case "enter", "previous": .default
        default: nil
        }
    }
}

/// The hidden field: always empty, so every edit is the keyboard's input as it comes.
final class LiveKeyTextField: UITextField, UITextFieldDelegate {
    /// Characters the keyboard inserted (a paste or an SMS code at once).
    var onText: ((String) -> Void)?
    /// Backspace, return, «⇥ Tab».
    var onKey: ((LiveKey) -> Void)?
    /// The accessory's «Вставить» (the system paste control): the clipboard's text, as one paste.
    var onPaste: ((String) -> Void)?
    /// «Скрыть», or the keyboard went by itself.
    var onHide: (() -> Void)?
    private(set) var traits = LiveKeyTraits()

    override init(frame: CGRect) {
        super.init(frame: frame)
        delegate = self
        // Nothing of it shows: no text, no caret.
        textColor = .clear
        tintColor = .clear
        backgroundColor = .clear
        autocorrectionType = .no
        autocapitalizationType = .none
        spellCheckingType = .no
        smartQuotesType = .no
        smartDashesType = .no
        smartInsertDeleteType = .no
        inlinePredictionType = .no
        accessibilityIdentifier = "live.keys"
        accessibilityLabel = String(localized: L.Live.field)
        // VoiceOver meets it only while it holds the keyboard.
        isAccessibilityElement = false
        // The accessory's paste control pastes into this field: plain text only.
        pasteConfiguration = UIPasteConfiguration(forAccepting: NSString.self)
        inputAccessoryView = accessory()
        addTarget(self, action: #selector(changed), for: .editingChanged)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    /// The keyboard's traits; the keyboard shows them at once when it is up.
    func apply(_ t: LiveKeyTraits) {
        guard t != traits else { return }
        traits = t
        keyboardType = t.keyboard
        returnKeyType = t.returnKey
        textContentType = t.content
        isSecureTextEntry = t.secure
        if isFirstResponder { reloadInputViews() }
    }

    override func becomeFirstResponder() -> Bool {
        let became = super.becomeFirstResponder()
        isAccessibilityElement = isFirstResponder
        return became
    }

    override func resignFirstResponder() -> Bool {
        let resigned = super.resignFirstResponder()
        isAccessibilityElement = isFirstResponder
        return resigned
    }

    /// Backspace always reaches the page, the field being empty (the keyboard repeats it while held, as it sees text).
    override var hasText: Bool { true }

    override func deleteBackward() {
        // An input method's composition is edited in place; anything else is the page's Backspace.
        if markedTextRange != nil || !(text ?? "").isEmpty {
            super.deleteBackward()
        } else {
            onKey?(.backspace)
        }
    }

    func textField(_ textField: UITextField, shouldChangeCharactersInRanges ranges: [NSValue],
                   replacementString string: String) -> Bool {
        // A composition (Japanese, Chinese…) builds in the field and goes once committed (`changed`).
        if markedTextRange != nil { return true }
        if !string.isEmpty { onText?(string) }
        return false
    }

    @objc private func changed() {
        guard markedTextRange == nil, let t = text, !t.isEmpty else { return }
        text = ""
        onText?(t)
    }

    /// The accessory's «Вставить»: the clipboard's text goes to the page as one `paste`, never typed in pieces.
    override func paste(itemProviders: [NSItemProvider]) {
        guard let provider = itemProviders.first(where: { $0.canLoadObject(ofClass: NSString.self) }) else { return }
        _ = provider.loadObject(ofClass: NSString.self) { [weak self] object, _ in
            guard let text = (object as? NSString).map({ String($0) }), !text.isEmpty else { return }
            Task { @MainActor in self?.onPaste?(text) }
        }
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        onKey?(.enter)
        return false
    }

    func textFieldDidEndEditing(_ textField: UITextField) {
        text = ""
        onHide?()
    }

    /// The row on the keyboard: «⇥ Tab», the system's «Вставить», «Скрыть» (LIVE-SPEC; mock-up P2).
    private func accessory() -> UIView {
        let bar = UIInputView(frame: CGRect(x: 0, y: 0, width: 320, height: 52), inputViewStyle: .keyboard)
        bar.allowsSelfSizing = true
        var tab = UIButton.Configuration.gray()
        tab.image = UIImage(systemName: "arrow.right.to.line")
        tab.imagePadding = 6
        tab.title = String(localized: L.Live.keysTab)
        tab.cornerStyle = .capsule
        let tabButton = UIButton(configuration: tab, primaryAction: UIAction { [weak self] _ in self?.onKey?(.tab) })
        tabButton.accessibilityIdentifier = "live.keys.tab"
        var hide = UIButton.Configuration.gray()
        hide.image = UIImage(systemName: "chevron.down")
        hide.imagePlacement = .trailing
        hide.imagePadding = 6
        hide.title = String(localized: L.Live.keysHide)
        hide.cornerStyle = .capsule
        let hideButton = UIButton(configuration: hide, primaryAction: UIAction { [weak self] _ in
            _ = self?.resignFirstResponder()
        })
        hideButton.accessibilityIdentifier = "live.keys.hide"
        let paste = UIPasteControl(configuration: {
            let c = UIPasteControl.Configuration()
            c.displayMode = .iconAndLabel
            c.cornerStyle = .capsule
            c.baseBackgroundColor = UIColor(named: "AccentColor") ?? .systemBlue
            c.baseForegroundColor = .white
            return c
        }())
        paste.target = self
        paste.accessibilityIdentifier = "live.keys.paste"
        let row = UIStackView(arrangedSubviews: [tabButton, paste, hideButton])
        row.axis = .horizontal
        row.spacing = 8
        row.alignment = .center
        row.distribution = .equalCentering
        row.translatesAutoresizingMaskIntoConstraints = false
        bar.addSubview(row)
        NSLayoutConstraint.activate([
            row.leadingAnchor.constraint(equalTo: bar.layoutMarginsGuide.leadingAnchor),
            row.trailingAnchor.constraint(equalTo: bar.layoutMarginsGuide.trailingAnchor),
            row.topAnchor.constraint(equalTo: bar.topAnchor, constant: 6),
            row.bottomAnchor.constraint(equalTo: bar.bottomAnchor, constant: -6),
            tabButton.heightAnchor.constraint(greaterThanOrEqualToConstant: 40),
            hideButton.heightAnchor.constraint(greaterThanOrEqualToConstant: 40),
            paste.heightAnchor.constraint(equalToConstant: 40),
        ])
        return bar
    }
}

/// The hidden field in SwiftUI: it has the keyboard while `active`, with the traits of `focus`.
struct LiveKeyField: UIViewRepresentable {
    let active: Bool
    let focus: LiveFocus?
    let onText: (String) -> Void
    let onKey: (LiveKey) -> Void
    let onPaste: (String) -> Void
    let onHide: () -> Void

    func makeUIView(context: Context) -> LiveKeyTextField {
        LiveKeyTextField(frame: CGRect(x: 0, y: 0, width: 1, height: 1))
    }

    func updateUIView(_ field: LiveKeyTextField, context: Context) {
        field.onText = onText
        field.onKey = onKey
        field.onPaste = onPaste
        field.onHide = onHide
        field.apply(LiveKeyTraits.of(focus))
        guard active != field.isFirstResponder else { return }
        let active = active
        // Not inside SwiftUI's update: the keyboard's own notifications change the layout.
        DispatchQueue.main.async {
            if active, field.window != nil, !field.isFirstResponder {
                _ = field.becomeFirstResponder()
            } else if !active, field.isFirstResponder {
                _ = field.resignFirstResponder()
            }
        }
    }
}
