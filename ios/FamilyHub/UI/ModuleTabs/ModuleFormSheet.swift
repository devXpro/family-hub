import HubKit
import SwiftUI

/// A module's form in a sheet (DESIGN.md §8.9), in the setup sheet's look: the form's title, its description and the
/// module's notice, the fields as the setup form draws them with their autofill hints (`FieldRow`), the module's
/// problem at its field or above them, and the submit button, which waits for the required fields. A form with a field
/// of a newer contract says "Update the app" and sends nothing.
struct ModuleFormSheet: View {
    let form: ModuleFormModel
    /// The tab's model takes the outcome: the module's answer closes the sheet.
    let finish: (ModuleFormModel.Outcome) async -> Void

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if form.form == nil {
                    if let error = form.loadError {
                        ErrorStateView(error: error) { Task { await form.load() } }
                    } else {
                        LoadingRows(count: 2)
                    }
                } else if form.weakened != nil {
                    WeakenedFormView(pins: false)
                } else if form.pinsDropped {
                    WeakenedFormView(pins: true)
                } else if !form.isDrawable {
                    UpdateAppView()
                } else if let gate = form.deviceGate, gate != .ready {
                    DeviceGateView(form: form, gate: gate)
                } else {
                    ModuleFormFields(form: form, finish: finish)
                }
            }
            .navigationTitle(Text(verbatim: form.title))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                }
            }
        }
        .task {
            guard form.form == nil else { return }
            await form.load()
        }
    }
}

/// The form's fields, with Save in the top bar (Cancel, the title, Save: the tab redesign's screen 3). Plain fields
/// (text, secret, sealed, date-time) share one card as before; a text area, a choice and a people field each have a
/// card of their own under a small label; a form that starts with an emoji and a text field shows them side by side.
private struct ModuleFormFields: View {
    let form: ModuleFormModel
    let finish: (ModuleFormModel.Outcome) async -> Void
    @FocusState private var focus: String?

    /// What the list draws below the header: a run of plain fields, or one rich field.
    private enum Chunk: Identifiable {
        case plain([FormField])
        case rich(FormField)

        var id: String {
            switch self {
            case .plain(let fields): fields.first?.key ?? ""
            case .rich(let field): field.key
            }
        }
    }

    private var chunks: [Chunk] {
        var out: [Chunk] = []
        var run: [FormField] = []
        let skipped = form.headerFields.map { Set([$0.emoji.key, $0.title.key]) } ?? []
        for field in form.fields where !skipped.contains(field.key) {
            switch field.type {
            case .textarea, .choice, .people, .emoji:
                if !run.isEmpty { out.append(.plain(run)); run = [] }
                out.append(.rich(field))
            default:
                run.append(field)
            }
        }
        if !run.isEmpty { out.append(.plain(run)) }
        return out
    }

    var body: some View {
        @Bindable var form = form
        List {
            if form.formDescription != nil || form.notice != nil {
                Section {
                } header: {
                    VStack(alignment: .leading, spacing: 12) {
                        if let description = form.formDescription {
                            Text(verbatim: description)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                        if let notice = form.notice {
                            Label {
                                Text(verbatim: notice).font(.subheadline).foregroundStyle(Color.primary)
                            } icon: {
                                Image(systemName: "info.circle").foregroundStyle(.secondary)
                            }
                        }
                    }
                    .textCase(nil)
                }
            }
            if let problem = form.problem, problem.field == nil {
                Section {
                    Label {
                        Text(verbatim: problem.text).font(.subheadline)
                    } icon: {
                        Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.orange)
                    }
                    .accessibilityAddTraits(.isStaticText)
                    .accessibilityIdentifier("form.problem")
                }
            }
            if let header = form.headerFields {
                Section {
                    EmojiTitleHeader(emoji: header.emoji, title: header.title, form: form, focus: $focus,
                                     error: error(header.title))
                        .id(header.title.key)
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 0, trailing: 0))
            }
            ForEach(chunks) { chunk in
                switch chunk {
                case .plain(let fields):
                    Section {
                        ForEach(fields) { field in
                            // A receiver's code is only what the person scans or types: no AutoFill suggestion for it.
                            FieldRow(field: FieldSpec(key: field.key, label: form.label(field), type: field.type,
                                                      required: field.required,
                                                      autocomplete: field.pinsReceiver ? nil : field.autocomplete,
                                                      sealedToDevice: field.sealsToDevice, scansQR: field.scansQR),
                                     value: binding(field.key), error: error(field), focus: $focus)
                        }
                    }
                case .rich(let field):
                    RichField(field: field, form: form, focus: $focus, error: error(field))
                }
            }
        }
        .scrollsFocusIntoView($focus)
        .accessibilityIdentifier("form.list")
        .errorAlert($form.error)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button { Task { await submit() } } label: {
                    if form.saving {
                        ProgressView()
                    } else if let title = form.submitTitle {
                        Text(verbatim: title)
                    } else {
                        Text(L.Services.save)
                    }
                }
                .onAccent()
                .buttonStyle(.borderedProminent)
                .tint(Color("AccentFill"))
                .disabled(!form.canSubmit)
                .accessibilityIdentifier("form.submit")
            }
        }
        .onAppear { focus = firstEmptyTextKey }
    }

    /// The first text-like field that is empty gets the keyboard (a form being edited does not pop it up).
    private var firstEmptyTextKey: String? {
        form.fields.first { field in
            switch field.type {
            case .text, .secret, .sealed, .textarea: (form.values[field.key] ?? "").isEmpty
            default: false
            }
        }?.key
    }

    private func error(_ field: FormField) -> Text? {
        if let problem = form.problem, problem.field == field.key { return Text(verbatim: problem.text) }
        return form.tooLong.contains(field.key) ? Text(L.Services.sealedLong) : nil
    }

    private func binding(_ key: String) -> Binding<String> {
        Binding(get: { form.values[key] ?? "" }, set: { form.values[key] = $0 })
    }

    private func submit() async {
        let outcome = await form.submit()
        await finish(outcome)
    }
}

/// The emoji tile and the title field side by side, at the top of a form that starts with an emoji and a text field.
private struct EmojiTitleHeader: View {
    let emoji: FormField
    let title: FormField
    let form: ModuleFormModel
    var focus: FocusState<String?>.Binding
    let error: Text?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            AdaptiveHStack(alignment: .center, spacing: 14) {
                EmojiTile(value: Binding(get: { form.values[emoji.key] ?? "" }, set: { form.values[emoji.key] = $0 }),
                          label: form.label(emoji), identifier: "field.\(emoji.key)")
                    .padding(.trailing, 4)
                    .padding(.bottom, 4)
                TextField(text: Binding(get: { form.values[title.key] ?? "" }, set: { form.values[title.key] = $0 }),
                          axis: .vertical) { Text(verbatim: form.label(title)) }
                    .font(.title3.weight(.semibold))
                    .lineLimit(1...3)
                    .focused(focus, equals: title.key)
                    .accessibilityLabel(Text(verbatim: form.label(title)))
                    .accessibilityIdentifier("field.\(title.key)")
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 12, style: .continuous))
            }
            if let error { error.font(.footnote).foregroundStyle(Color.dangerText) }
        }
        .padding(.horizontal, 4)
    }
}

/// The emoji tile (60 pt): the emoji big, a small pencil at its corner; a tap opens the emoji keyboard, and it keeps one
/// emoji.
private struct EmojiTile: View {
    @Binding var value: String
    let label: String
    let identifier: String
    @ScaledMetric(relativeTo: .title) private var scale: CGFloat = 1

    var body: some View {
        let side = 60 * scale.tileFactor
        EmojiField(value: $value, fontSize: 30 * scale.tileFactor)
            .frame(width: side, height: side)
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
            .overlay(alignment: .bottomTrailing) {
                Image(systemName: "pencil")
                    .font(.system(size: 11, weight: .heavy))
                    .foregroundStyle(.white)
                    .frame(width: 22, height: 22)
                    .background(Color.accentColor, in: .circle)
                    .overlay(Circle().stroke(Color(.systemGroupedBackground), lineWidth: 3))
                    .offset(x: 4, y: 4)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Text(L.Tabs.emojiChange))
            .accessibilityValue(Text(verbatim: value.isEmpty ? label : "\(label): \(value)"))
            .accessibilityIdentifier(identifier)
            .accessibilityAddTraits(.isButton)
    }
}

/// A text field that shows the emoji keyboard and keeps the last emoji typed, nothing else.
private struct EmojiField: UIViewRepresentable {
    @Binding var value: String
    let fontSize: CGFloat

    func makeUIView(context: Context) -> EmojiTextField {
        let field = EmojiTextField()
        field.delegate = context.coordinator
        field.textAlignment = .center
        field.font = .systemFont(ofSize: fontSize)
        field.tintColor = .clear
        field.attributedPlaceholder = NSAttributedString(string: "🙂", attributes: [
            .font: UIFont.systemFont(ofSize: fontSize), .foregroundColor: UIColor.tertiaryLabel,
        ])
        field.isAccessibilityElement = false
        return field
    }

    func updateUIView(_ field: EmojiTextField, context: Context) {
        context.coordinator.value = $value
        field.font = .systemFont(ofSize: fontSize)
        if field.text != value { field.text = value }
    }

    func makeCoordinator() -> Coordinator { Coordinator(value: $value) }

    final class Coordinator: NSObject, UITextFieldDelegate {
        var value: Binding<String>

        init(value: Binding<String>) { self.value = value }

        func textField(_ textField: UITextField, shouldChangeCharactersIn range: NSRange,
                       replacementString string: String) -> Bool {
            if string.isEmpty {
                textField.text = ""
                value.wrappedValue = ""
            } else if let emoji = string.last(where: EmojiField.isEmoji) {
                textField.text = String(emoji)
                value.wrappedValue = String(emoji)
            }
            return false
        }
    }

    /// An emoji: a pictograph, a flag or a keycap, not a plain digit or letter.
    static func isEmoji(_ character: Character) -> Bool {
        guard let first = character.unicodeScalars.first, first.properties.isEmoji else { return false }
        return first.value > 0xFF || character.unicodeScalars.count > 1
    }
}

/// A `UITextField` whose keyboard is the emoji one.
private final class EmojiTextField: UITextField {
    override var textInputMode: UITextInputMode? {
        UITextInputMode.activeInputModes.first { $0.primaryLanguage == "emoji" } ?? super.textInputMode
    }

    // A context identifier of its own lets the system remember that this field wants the emoji keyboard.
    override var textInputContextIdentifier: String? { "emoji.field" }
}

/// A text area, a choice or a people field: its card, under its label.
private struct RichField: View {
    let field: FormField
    let form: ModuleFormModel
    var focus: FocusState<String?>.Binding
    let error: Text?

    private var label: String { form.label(field) }
    private var value: Binding<String> {
        Binding(get: { form.values[field.key] ?? "" }, set: { form.values[field.key] = $0 })
    }

    var body: some View {
        switch field.type {
        case .textarea: textarea
        case .choice: choice
        case .people: people
        default: EmptyView()
        }
    }

    private var errorRow: some View {
        Group {
            if let error { error.font(.footnote).foregroundStyle(Color.dangerText) }
        }
    }

    private var textarea: some View {
        Section {
            TextField(text: value, axis: .vertical) { Text(verbatim: label) }
                .lineLimit(3...8)
                .focused(focus, equals: field.key)
                .accessibilityLabel(Text(verbatim: label))
                .accessibilityIdentifier("field.\(field.key)")
                .id(field.key)
        } header: {
            Text(verbatim: label)
        } footer: {
            errorRow
        }
    }

    @ViewBuilder private var choice: some View {
        let options = form.options(field)
        if options.count <= 3 {
            Section {
                Picker(selection: value) {
                    ForEach(options) { option in Text(verbatim: Self.title(option)).tag(option.id) }
                } label: { Text(verbatim: label) }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                    .accessibilityIdentifier("field.\(field.key)")
            } header: {
                Text(verbatim: label)
            } footer: {
                errorRow
            }
        } else {
            Section {
                Picker(selection: value) {
                    if !field.required { Text(verbatim: "–").tag("") }
                    ForEach(options) { option in Text(verbatim: Self.title(option)).tag(option.id) }
                } label: { Text(verbatim: label) }
                    .pickerStyle(.menu)
                    .accessibilityIdentifier("field.\(field.key)")
            } footer: {
                errorRow
            }
        }
    }

    private var people: some View {
        Section {
            FlowLayout(spacing: 8) {
                ForEach(form.options(field)) { option in
                    PersonToggle(option: option, isOn: selected.contains(option.id)) {
                        form.toggle(option.id, in: field)
                    }
                    .accessibilityIdentifier("people.\(field.key).\(option.id)")
                }
            }
            .padding(.vertical, 6)
        } header: {
            Text(verbatim: label)
        } footer: {
            errorRow
        }
    }

    private var selected: Set<String> {
        Set((form.values[field.key] ?? "").split(separator: ",").map(String.init))
    }

    private static func title(_ option: FormOption) -> String {
        option.emoji.map { "\($0) \(option.label)" } ?? option.label
    }
}

/// A person as a toggle: their coloured circle and name; chosen, it is tinted and has a check mark.
private struct PersonToggle: View {
    let option: FormOption
    let isOn: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 7) {
                PersonCircle(person: PersonDisplay(option), size: 26, dimmed: !isOn)
                Text(verbatim: option.label)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(isOn ? Color.primary : Color.secondary)
                    .nameText()
                if isOn {
                    Image(systemName: "checkmark")
                        .font(.footnote.weight(.bold))
                        .foregroundStyle(Color.accentColor)
                }
            }
            .padding(4)
            .padding(.trailing, 8)
            .background(isOn ? Color.accentColor.opacity(0.18) : Color.clear, in: .capsule)
            .overlay { if !isOn { Capsule().stroke(Color(.separator), lineWidth: 1.5) } }
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: option.label))
        .accessibilityAddTraits(isOn ? [.isButton, .isSelected] : .isButton)
    }
}

/// A form with fields sealed to the device that this iPhone cannot fill yet: nothing is drawn and nothing is sent.
/// Without keys the hub takes, a button opens «Notifications and calls» (where «Confirm on This iPhone» makes them) in
/// the sheet; back here, the form is read again for the key ids the hub takes now.
private struct DeviceGateView: View {
    let form: ModuleFormModel
    let gate: ModuleFormModel.DeviceGate
    @Environment(AppModel.self) private var appModel
    @State private var left = false

    var body: some View {
        ContentUnavailableView {
            Label {
                Text(gate == .needsKeys ? L.Tabs.deviceTitle : L.Tabs.deviceHubTitle)
            } icon: {
                Image(systemName: gate == .needsKeys ? "faceid" : "lock.trianglebadge.exclamationmark")
            }
            .accessibilityIdentifier(gate == .needsKeys ? "form.device.keys" : "form.device.hub")
        } description: {
            Text(gate == .needsKeys ? L.Tabs.deviceText : L.Tabs.deviceHubText)
        } actions: {
            if gate == .needsKeys {
                NavigationLink {
                    NotifySettingsView(hub: form.hub, push: appModel.push)
                        .environment(form.hub)
                        .onAppear { left = true }
                } label: {
                    Text(L.Tabs.deviceOpen)
                }
                .buttonStyle(.borderedProminent)
                .accessibilityIdentifier("form.device.settings")
            }
        }
        .onAppear {
            guard left else { return }
            left = false
            Task { await form.load() }
        }
    }
}

/// A form that no longer seals to this iPhone a field it once did (`ModuleFormModel.weakened`), or no longer has the
/// `pins: receiver` field it had (`pins`, `ModuleFormModel.pinsDropped`): nothing is drawn and nothing is sent.
private struct WeakenedFormView: View {
    let pins: Bool

    var body: some View {
        ContentUnavailableView {
            Label { Text(L.Tabs.weakenedTitle) } icon: { Image(systemName: "lock.trianglebadge.exclamationmark") }
        } description: {
            Text(pins ? L.Tabs.pinsDroppedText : L.Tabs.weakenedText)
        }
        .accessibilityIdentifier(pins ? "form.pinsDropped" : "form.weakened")
    }
}

/// A form or a setup step with a field this app does not know: nothing is drawn and nothing is sent.
struct UpdateAppView: View {
    var body: some View {
        ContentUnavailableView {
            Label { Text(L.Tabs.updateTitle) } icon: { Image(systemName: "arrow.down.app") }
        } description: {
            Text(L.Tabs.updateText)
        }
        .accessibilityIdentifier("form.update")
    }
}
