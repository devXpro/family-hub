import HubKit
import SwiftUI

/// A module's form in a sheet (DESIGN.md §8.9): ✕ and the title in the top bar with ✓ (the module's submit word is its
/// VoiceOver label), the form's description as the first card's header, the fields stacked inside their cards
/// (`FieldRow`), fields sealed to this iPhone in a card of their own, the module's problem at its field or above them.
/// ✕ with changes asks first. A form whose only field is a code to scan opens on the camera (`ScanFormView`). When the
/// module's answer names a confirmation (`TabActionResult.confirm`), the same sheet turns into it
/// (`ConfirmInPlaceView`); a pairing form answered without one waits a few seconds for it. A form with a field of a
/// newer contract says "Update the app" and sends nothing.
struct ModuleFormSheet: View {
    let form: ModuleFormModel
    /// The tab's model takes the outcome: the module's answer closes the sheet.
    let finish: (ModuleFormModel.Outcome) async -> Void

    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.scenePhase) private var scenePhase
    @State private var asksDiscard = false
    /// ✓ was pressed: the fields send (they drop the keyboard first).
    @State private var submits = 0

    var body: some View {
        NavigationStack {
            Group {
                switch form.stage {
                case .confirming:
                    if let confirmation = form.confirmation {
                        ConfirmInPlaceView(form: form, model: confirmation) {
                            Task { await close(toast: false) }
                        }
                    }
                case .waiting:
                    ConfirmWaitingView()
                case .fields:
                    fields
                }
            }
            .navigationTitle(Text(verbatim: form.title))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // The sheet's title is never cut (R8): it wraps between ✕ and ✓, with no hyphenation.
                ToolbarItem(placement: .principal) {
                    Text(verbatim: form.title)
                        .font(.headline)
                        .multilineTextAlignment(.center)
                        .lineLimit(3)
                        .minimumScaleFactor(0.85)
                        .noHyphenation()
                        .accessibilityAddTraits(.isHeader)
                }
                // ✓ from the first frame, off while the form is read and opened (one item: it never arrives after the
                // fields).
                if showsSubmit {
                    FormSubmitItem(form: form) { submits += 1 }
                }
                ToolbarItem(placement: .cancellationAction) {
                    Button(role: .close) { attemptClose() }
                        .accessibilityIdentifier("form.close")
                        .confirmationDialog(Text(L.Forms.discardTitle), isPresented: $asksDiscard,
                                            titleVisibility: .visible) {
                            Button(role: .destructive) {
                                form.closed()
                                dismiss()
                            } label: { Text(L.Forms.discard) }
                            Button(role: .cancel) {} label: { Text(L.Forms.keepEditing) }
                        }
                }
            }
        }
        .presentationDetents(detents)
        // The scan layout's sheet is opaque, as the mockup draws it (a short glass sheet would show the tab through).
        // Decided once the form is read, so the sheet's content keeps its identity when the detent changes.
        .modifier(OpaqueShortSheet(on: form.form?.scanLayoutField != nil))
        // Unsaved changes, a submit on its way or a decision being made: no swipe away.
        // Opened values are wiped before the sheet goes, so it never goes by a swipe while it holds them.
        .interactiveDismissDisabled(form.isDirty && form.stage == .fields || form.saving || deciding
                                    || form.sealedMode == .prefilled)
        .task {
            guard form.form == nil else { return }
            await form.load()
        }
        .onChange(of: form.waitedOut) { _, out in
            if out { Task { await close(toast: true) } }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active {
                // In front at once (the task below may run after a newer `.inactive`, and then does nothing).
                form.sceneEntering()
                Task { await form.sceneReturned() }
            } else {
                form.sceneLeft()
                // At once, not through a Task: the cover is drawn before the system's snapshot.
                form.sceneLeaving(phase)
            }
        }
        .onReceive(NotificationCenter.default.publisher(
            for: UIApplication.protectedDataWillBecomeUnavailableNotification)) { _ in form.protectedDataGone() }
        .onReceive(NotificationCenter.default.publisher(
            for: UIApplication.protectedDataDidBecomeAvailableNotification)) { _ in form.protectedDataBack() }
        .onReceive(NotificationCenter.default.publisher(for: UIScreen.capturedDidChangeNotification)) { note in
            form.captured((note.object as? UIScreen)?.isCaptured ?? false)
        }
        .onAppear { form.readCapture() }
        .onDisappear { form.closed() }
    }

    /// One placeholder, with one identity, from the read to the values: the Face ID that opens saved data does not
    /// start a second one.
    private var fields: some View {
        LoadingGate(isLoading: (form.form == nil && form.loadError == nil) || form.sealedMode == .opening) {
            loaded
        } placeholder: {
            FormSkeleton(shows: $0, fields: form.form?.fields)
        }
    }

    /// The sheet's ✓: while the fields are read or opened, and with the fields (a scan layout has its own).
    private var showsSubmit: Bool {
        guard form.stage == .fields else { return false }
        let loading = (form.form == nil && form.loadError == nil) || form.sealedMode == .opening
        if loading { return form.form?.scanLayoutField == nil }
        return form.form != nil && form.weakened == nil && !form.pinsDropped && form.isDrawable
            && (form.deviceGate == nil || form.deviceGate == .ready) && form.scanField == nil
    }

    @ViewBuilder private var loaded: some View {
        if form.form == nil {
            if let error = form.loadError {
                if (error as? HubError)?.isDemoRefusal == true {
                    DemoRefusalView { Task { await close(toast: false) } }
                } else {
                    ErrorStateView(error: error) { Task { await form.load() } }
                }
            }
        } else if form.weakened != nil {
            WeakenedFormView(pins: false)
        } else if form.pinsDropped {
            WeakenedFormView(pins: true)
        } else if !form.isDrawable {
            UpdateAppView()
        } else if let gate = form.deviceGate, gate != .ready {
            DeviceGateView(form: form, gate: gate)
        } else if let field = form.scanField {
            ScanFormView(form: form, field: field) { await submit() }
                .errorAlert(Binding(get: { form.error }, set: { form.error = $0 }))
        } else {
            ModuleFormFields(form: form, submits: submits) { await submit() }
        }
    }

    /// The scan layout's camera and its confirmation sit in a sheet 560 pt tall (the whole screen at the
    /// accessibility sizes, and for typing the code); every other form is a full sheet.
    private var detents: Set<PresentationDetent> {
        guard form.form?.scanLayoutField != nil, !typeSize.isAccessibilitySize else { return [.large] }
        if form.stage == .fields && form.scanMode == .code { return [.large] }
        return [.height(560)]
    }

    /// A confirmation in the sheet is being decided (Face ID, sending).
    private var deciding: Bool {
        form.stage == .confirming && form.confirmation?.phase == .working
    }

    /// ✕: with changes in the fields, asks first.
    private func attemptClose() {
        if form.stage == .fields && form.isDirty && form.answer == nil {
            asksDiscard = true
        } else {
            Task { await close(toast: form.stage == .waiting) }
        }
    }

    /// The sheet closes; when the module took the form, the tab takes its answer (its toast only when `toast`).
    private func close(toast: Bool) async {
        form.closed()
        if let answer = form.closingAnswer(toast: toast) {
            await finish(.done(answer))
        } else {
            dismiss()
        }
    }

    /// ✓ (or a scanned code): the module's answer either closes the sheet, or the sheet stays as the confirmation the
    /// module asked for.
    private func submit() async {
        let outcome = await form.submit()
        if case .done(let result) = outcome {
            if await form.take(result) { return }
            // The sheet closes before anything else shows (its sealed values wiped); a confirmation the answer names
            // opens over the tab only if it passes the phone's rules there.
            form.closed()
            if let answer = form.closingAnswer(toast: true) {
                await finish(.done(answer))
                return
            }
        }
        await finish(outcome)
    }
}

/// The background of a form's sheet: opaque, never glass (iD7): the scan layout's the system's opaque one, a form's
/// the grouped background of its fields.
private struct OpaqueShortSheet: ViewModifier {
    let on: Bool

    func body(content: Content) -> some View {
        content.presentationBackground(on ? Color(.secondarySystemBackground) : Color(.systemGroupedBackground))
    }
}

/// ✓ of a form's top bar: the system's confirm button (an icon; the module's submit word is its VoiceOver label),
/// visibly dimmed until the form can be sent, a spinner while it is.
struct FormSubmitItem: ToolbarContent {
    let form: ModuleFormModel
    let action: () -> Void

    var body: some ToolbarContent {
        SheetConfirmItem(enabled: form.canSubmit, busy: form.saving,
                         label: form.submitTitle ?? String(localized: L.Services.save), id: "form.submit",
                         action: action)
    }
}

/// The ✓ of a sheet's top bar (a module's form, the setup sheet): the system's confirm button on the accent; while it
/// can't be pressed, the accent at 32 % under the glyph at 45 % (the system's disabled look is a grey circle, which
/// reads as a second ✕); a spinner in its place while the sheet sends.
struct SheetConfirmItem: ToolbarContent {
    let enabled: Bool
    let busy: Bool
    /// Its VoiceOver label: the module's submit word, «Save», «Next».
    let label: String
    let id: String
    let action: () -> Void

    var body: some ToolbarContent {
        if busy {
            ToolbarItem(placement: .confirmationAction) {
                ProgressView()
                    .accessibilityLabel(Text(verbatim: label))
                    .accessibilityIdentifier("\(id).busy")
            }
        } else if enabled {
            ToolbarItem(placement: .confirmationAction) {
                Button(role: .confirm, action: action)
                    .accessibilityLabel(Text(verbatim: label))
                    .accessibilityIdentifier(id)
            }
        } else {
            ToolbarItem(placement: .confirmationAction) {
                // Drawn by hand, as SwiftUI greys a disabled toolbar button whatever its tint; VoiceOver still gets a
                // dimmed button.
                Image(systemName: "checkmark")
                    .resizable()
                    .fontWeight(.semibold)
                    .scaledToFit()
                    .frame(width: 17, height: 17)
                    .foregroundStyle(.white.opacity(0.45))
                    .frame(width: 44, height: 44)
                    .glassEffect(.regular.tint(Color.accentColor.opacity(0.32)), in: .circle)
                    .accessibilityRepresentation {
                        Button(action: {}) { Text(verbatim: label) }.disabled(true)
                    }
                    .accessibilityIdentifier(id)
            }
            .sharedBackgroundVisibility(.hidden)
        }
    }
}

/// The footer of the card of fields sealed to this iPhone: where they stay, or that Face ID opened them, and why a
/// saved value was not opened (SEALED-PREFILL §2.6).
private struct SealedFooter: View {
    let mode: SealedMode

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label { Text(mode == .prefilled ? L.Forms.prefillFooter : L.Forms.sealedFooter) } icon: {
                Image(systemName: "lock.fill")
            }
            .accessibilityIdentifier("form.sealed.footer")
            if let reason {
                Text(reason)
                    .padding(.leading, 22)
                    .accessibilityIdentifier("form.prefill.reason")
            }
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
    }

    private var reason: LocalizedStringResource? {
        guard case .fallback(let why) = mode else { return nil }
        return switch why {
        case .cancel: L.Forms.prefillCancel
        case .other: L.Forms.prefillOther
        case .gone: L.Forms.prefillGone
        case .mismatch: L.Forms.prefillMismatch
        case .fail: L.Forms.prefillFail
        }
    }
}

/// What covers a sealed row while the app is not in front, the screen is captured, or the return from the background
/// waits for Face ID.
private struct SealedCover: View {
    var body: some View {
        Rectangle()
            .fill(Color(.secondarySystemGroupedBackground))
            .overlay { Image(systemName: "lock.fill").foregroundStyle(.secondary) }
            .accessibilityElement()
            .accessibilityLabel(Text(L.Forms.sealedCovered))
            .accessibilityIdentifier("form.sealed.cover")
    }
}

/// The form's fields. A run of plain fields shares one card, a run of fields sealed to this iPhone has a card of its
/// own (its footer says where they stay), and a text area, a choice and a people field each have their own card; a
/// form that starts with an emoji and a text field shows them side by side. Every label is inside its card.
private struct ModuleFormFields: View {
    let form: ModuleFormModel
    /// Grows with each press of the sheet's ✓.
    let submits: Int
    let submit: () async -> Void
    @State private var focus: String?

    /// What the list draws below the header: a run of plain fields, a run of fields sealed to the device, or one rich
    /// field.
    private enum Chunk: Identifiable {
        case plain([FormField])
        case device([FormField])
        case rich(FormField)

        var id: String {
            switch self {
            case .plain(let fields), .device(let fields): fields.first?.key ?? ""
            case .rich(let field): field.key
            }
        }
    }

    private var chunks: [Chunk] {
        var out: [Chunk] = []
        var run: [FormField] = []
        var device = false
        func flush() {
            if !run.isEmpty { out.append(device ? .device(run) : .plain(run)) }
            run = []
        }
        let skipped = form.headerFields.map { Set([$0.emoji.key, $0.title.key]) } ?? []
        for field in form.fields where !skipped.contains(field.key) {
            switch field.type {
            case .textarea, .choice, .people, .emoji:
                flush()
                out.append(.rich(field))
            default:
                if field.sealsToDevice != device { flush() }
                device = field.sealsToDevice
                run.append(field)
            }
        }
        flush()
        return out
    }

    /// The fields typed into, in the form's order: the return key moves through them.
    private var typedKeys: [String] {
        let skipped = form.headerFields.map { Set([$0.emoji.key]) } ?? []
        return form.fields.filter { field in
            guard !skipped.contains(field.key) else { return false }
            switch field.type {
            case .text, .secret, .sealed: return true
            default: return false
            }
        }.map(\.key)
    }

    var body: some View {
        @Bindable var form = form
        ScrollViewReader { proxy in
            List {
                ForEach(Array(sections.enumerated()), id: \.element.id) { index, section in
                    sectionView(section, first: index == 0)
                }
            }
            .listSectionSpacing(20)
            .contentMargins(.top, 8, for: .scrollContent)
            .scrollDismissesKeyboard(.interactively)
            .scrollsFocusIntoView($focus)
            .allowsHitTesting(!form.saving)
            .onChange(of: form.problemCount) { reactToProblem(proxy) }
        }
        .accessibilityIdentifier("form.list")
        .sensoryFeedback(.error, trigger: form.problemCount)
        .errorAlert($form.error)
        // The keyboard goes down first: the sheet may close with the answer.
        .onChange(of: submits) {
            focus = nil
            Task { await submit() }
        }
        // An edit form opens on what it holds, with no keyboard; a new one on its first empty field.
        .onAppear { focus = form.isEdit ? nil : firstEmptyTextKey }
    }

    /// The list's cards, in order: the form's problem, the module's notice, the emoji and title, then the fields.
    private enum Part: Identifiable {
        case problem(String)
        case notice(String)
        case header
        case chunk(Chunk)

        var id: String {
            switch self {
            case .problem: "part.problem"
            case .notice: "part.notice"
            case .header: "part.header"
            case .chunk(let chunk): "chunk.\(chunk.id)"
            }
        }
    }

    private var sections: [Part] {
        var out: [Part] = []
        if let problem = form.problem, problem.field == nil { out.append(.problem(problem.text)) }
        if let notice = form.notice { out.append(.notice(notice)) }
        if form.headerFields != nil { out.append(.header) }
        out += chunks.map(Part.chunk)
        return out
    }

    /// One card; the form's description is the first card's header (at most two lines).
    @ViewBuilder private func sectionView(_ part: Part, first: Bool) -> some View {
        Section {
            switch part {
            case .problem(let text):
                Label {
                    Text(verbatim: text).font(.subheadline)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
                .accessibilityAddTraits(.isStaticText)
                .accessibilityIdentifier("form.problem")
            case .notice(let text):
                Label {
                    Text(verbatim: text).font(.subheadline).foregroundStyle(Color.primary)
                } icon: {
                    Image(systemName: "info.circle.fill").foregroundStyle(.secondary)
                }
                .accessibilityIdentifier("form.notice")
            case .header:
                if let header = form.headerFields {
                    EmojiTitleHeader(emoji: header.emoji, title: header.title, form: form, focus: $focus,
                                     error: error(header.title))
                        .id(header.title.key)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 0, trailing: 0))
                }
            case .chunk(let chunk):
                chunkRows(chunk)
            }
        } header: {
            if first, let description = form.formDescription {
                Text(verbatim: description)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .textCase(nil)
                    .readableLineLimit(2)
                    .accessibilityIdentifier("form.description")
            }
        } footer: {
            if case .chunk(.device) = part {
                SealedFooter(mode: form.sealedMode)
            }
        }
    }

    @ViewBuilder private func chunkRows(_ chunk: Chunk) -> some View {
        switch chunk {
        case .plain(let fields):
            ForEach(fields) { field in
                FieldRow(field: spec(field), value: binding(field.key), error: error(field), focus: $focus,
                         returnKey: next(after: field.key) == nil ? .done : .next,
                         onReturn: { focus = next(after: field.key) })
                    .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                    .id(field.key)
            }
        case .device(let fields):
            // A wipe makes these rows again (their undo stacks go with them); a cover hides them.
            ForEach(fields) { field in
                FieldRow(field: spec(field), value: binding(field.key), error: error(field), focus: $focus,
                         returnKey: next(after: field.key) == nil ? .done : .next,
                         onReturn: { focus = next(after: field.key) }, covered: form.cardCovered)
                    .id("\(field.key).\(form.wipeCount)")
                    .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                    .overlay { if form.cardCovered { SealedCover() } }
                    .accessibilityHidden(form.cardCovered)
            }
            if form.sealedMode == .locked || form.sealedMode == .fallback(.cancel) {
                Button { Task { await form.retryPrefill() } } label: {
                    Label { Text(L.Forms.prefillOpen) } icon: { Image(systemName: "faceid") }
                }
                .accessibilityIdentifier("form.prefill.open")
            }
        case .rich(let field):
            RichField(field: field, form: form, focus: $focus, error: error(field))
                .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                .id(field.key)
        }
    }

    private func spec(_ field: FormField) -> FieldSpec {
        // A receiver's code is only what the person scans or types: no AutoFill suggestion for it.
        let help = form.urlChanged(field) ? String(localized: L.Forms.prefillURLChanged) : form.help(field)
        return FieldSpec(key: field.key, label: form.label(field), type: field.type, required: field.required,
                         autocomplete: field.pinsReceiver ? nil : field.autocomplete,
                         sealedToDevice: field.sealsToDevice, scansQR: field.scansQR, pins: field.pinsReceiver,
                         help: help, context: "form.\(form.moduleID).\(form.formID).\(field.key)",
                         forcedMask: form.forcesMask(field), prompt: form.sealedPrompt(field))
    }

    /// The field the return key moves to after `key`; nil after the last.
    private func next(after key: String) -> String? {
        let keys = typedKeys
        guard let i = keys.firstIndex(of: key), i + 1 < keys.count else { return nil }
        return keys[i + 1]
    }

    /// A problem appeared: its field takes focus (or comes into view), and VoiceOver says it.
    private func reactToProblem(_ proxy: ScrollViewProxy) {
        guard let problem = form.problem else { return }
        AccessibilityNotification.Announcement(problem.text).post()
        guard let key = problem.field else {
            withAnimation { proxy.scrollTo("part.problem", anchor: .top) }
            return
        }
        // A field sealed to the device that holds an opened value never takes the keyboard on the module's cue (SR2
        // L-5): it only comes into view.
        if typedKeys.contains(key) && !form.holdsOpenedValue(key) {
            focus = key
        } else {
            let sealed = form.fields.contains { $0.key == key && $0.sealsToDevice }
            withAnimation { proxy.scrollTo(sealed ? "\(key).\(form.wipeCount)" : key, anchor: .center) }
        }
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
}

/// The emoji tile and the title field side by side, at the top of a form that starts with an emoji and a text field.
private struct EmojiTitleHeader: View {
    let emoji: FormField
    let title: FormField
    let form: ModuleFormModel
    @Binding var focus: String?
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
                    .formFocus($focus, key: title.key)
                    .accessibilityLabel(Text(verbatim: form.label(title)))
                    .accessibilityIdentifier("field.\(title.key)")
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 12, style: .continuous))
            }
            FieldNotes(error: error, help: form.help(title))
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

/// A text area, a choice or a people field, in its own card with its label inside: a text area and a people field
/// stacked (the label, then the control), a choice of up to three options as a segmented control under its label, and
/// a longer one as a Settings row (the label leading, the menu trailing).
private struct RichField: View {
    let field: FormField
    let form: ModuleFormModel
    @Binding var focus: String?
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

    private var title: some View {
        Text(verbatim: label)
            .font(.subheadline)
            .foregroundStyle(.secondary)
    }

    private var textarea: some View {
        VStack(alignment: .leading, spacing: 2) {
            title.accessibilityHidden(true)
            TextField(text: value, prompt: Text(field.required ? L.Forms.required : L.Forms.optional),
                      axis: .vertical) { Text(verbatim: label) }
                .font(.body)
                .lineLimit(3...8)
                .formFocus($focus, key: field.key)
                .accessibilityLabel(Text(verbatim: label))
                .accessibilityHint(Text(verbatim: form.help(field) ?? ""))
                .accessibilityIdentifier("field.\(field.key)")
            FieldNotes(error: error, help: form.help(field))
        }
        .contentShape(Rectangle())
        .onTapGesture { focus = field.key }
    }

    @ViewBuilder private var choice: some View {
        let options = form.options(field)
        if options.count <= 3 {
            VStack(alignment: .leading, spacing: 6) {
                title
                Picker(selection: value) {
                    ForEach(options) { option in Text(verbatim: Self.title(option)).tag(option.id) }
                } label: { Text(verbatim: label) }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .accessibilityIdentifier("field.\(field.key)")
                FieldNotes(error: error, help: form.help(field))
            }
        } else {
            VStack(alignment: .leading, spacing: 0) {
                Picker(selection: value) {
                    if !field.required { Text(verbatim: "–").tag("") }
                    ForEach(options) { option in Text(verbatim: Self.title(option)).tag(option.id) }
                } label: { Text(verbatim: label) }
                    .pickerStyle(.menu)
                    .accessibilityIdentifier("field.\(field.key)")
                FieldNotes(error: error, help: form.help(field))
            }
        }
    }

    private var people: some View {
        VStack(alignment: .leading, spacing: 8) {
            title
            FlowLayout(spacing: 8) {
                ForEach(form.options(field)) { option in
                    PersonToggle(option: option, isOn: selected.contains(option.id)) {
                        form.toggle(option.id, in: field)
                    }
                    .accessibilityIdentifier("people.\(field.key).\(option.id)")
                }
            }
            FieldNotes(error: error, help: form.help(field))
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
