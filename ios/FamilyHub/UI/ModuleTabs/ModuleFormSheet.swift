import HubKit
import SwiftUI

/// A form that was tapped for, until its sheet is on the screen.
struct FormWait: Equatable {
    /// The control that was pressed.
    let opener: TabActionRequest
    /// It spins: the form takes longer than a moment, and nobody knows yet what its sheet looks like.
    var spins = false
}

/// A screen whose controls open forms: a module's tab, a row's page.
@MainActor
protocol FormHost: AnyObject, Observable {
    /// The form tapped for: its sheet is up, or on its way (`formWait`).
    var openForm: ModuleFormModel? { get set }
    var formWait: FormWait? { get set }
}

extension FormHost {
    /// A control was pressed (nil: one that opens no form). The one that waits for its form already takes no second tap;
    /// another one takes its place.
    func takesTap(_ opener: TabActionRequest?) -> Bool {
        guard let formWait else { return true }
        if formWait.opener == opener { return false }
        leaveForm()
        return true
    }

    /// The person went on before the sheet was up: it does not come any more, nor does the Face ID of its saved values.
    func leaveForm() {
        guard formWait != nil else { return }
        openForm?.closed()
        openForm = nil
        formWait = nil
    }

    /// The control `opener` names spins.
    func spins(_ opener: TabActionRequest) -> Bool { formWait?.spins == true && formWait?.opener == opener }
}

extension View {
    /// Shows a module's form in a sheet. The tap reads the form, and the sheet rises once it is here: most forms open
    /// whole. One that takes longer than `ScreenTiming.pushHold` rises with its still bars when its shape is known from the
    /// last time; else the pressed control spins and the screen stays until the form is read, or cannot be. Leaving the
    /// screen meanwhile ends the wait. `closed` says whether the form was sent before its sheet went; `finish` takes the
    /// outcome of a submit.
    func formSheet<Host: FormHost>(_ host: Host, closed: @escaping (_ wasSent: Bool) -> Void = { _ in },
                                   finish: @escaping (ModuleFormModel.Outcome) async -> Void) -> some View {
        modifier(FormSheetPresenter(host: host, closed: closed, finish: finish))
    }
}

private struct FormSheetPresenter<Host: FormHost>: ViewModifier {
    let host: Host
    let closed: (Bool) -> Void
    let finish: (ModuleFormModel.Outcome) async -> Void

    /// A form whose sheet is up or coming up, and since when the person waits for it.
    private struct Risen {
        let form: ModuleFormModel
        let tapped: ContinuousClock.Instant
        var wasSent = false
    }

    @State private var risen: Risen?

    func body(content: Content) -> some View {
        content
            .task(id: host.openForm?.id) { await rise() }
            .sheet(item: Binding(get: { host.openForm?.id == risen?.form.id ? host.openForm : nil },
                                 set: { host.openForm = $0 }), onDismiss: {
                // Sent: its answer came back, or it went out and nobody knows what came of it.
                let wasSent = risen.map { $0.wasSent || $0.form.answer != nil } ?? false
                if host.openForm == nil { risen = nil }
                closed(wasSent)
            }) { form in
                ModuleFormSheet(form: form, waitingSince: risen?.tapped) { outcome in
                    risen?.wasSent = true
                    await finish(outcome)
                }
                // The pressed control waits until here: a sheet may come well after it was asked for (the menu it was
                // chosen in has to close first).
                .onAppear { if host.openForm?.id == form.id { host.formWait = nil } }
            }
    }

    /// A sheet that is not there by then does not come (something else is over the screen).
    private static var sheetLimit: Duration { .seconds(5) }

    private func rise() async {
        // Of two pages of a stack with the same host the one in front takes the form (`task` runs there alone).
        guard let form = host.openForm, risen?.form.id != form.id, host.formWait == nil else { return }
        let tapped = ContinuousClock.now
        host.formWait = FormWait(opener: form.opener)
        Task { await form.load() }
        let isKnown = form.hub.document(of: form.moduleID).formShapes[form.formID] != nil
        while form.form == nil && form.loadError == nil {
            if tapped.duration(to: .now) >= ScreenTiming.pushHold {
                if isKnown { break }
                if host.formWait?.spins == false { host.formWait?.spins = true }
            }
            guard await stays(form) else { return }
        }
        guard host.openForm?.id == form.id else { return }
        risen = Risen(form: form, tapped: tapped)
        let asked = ContinuousClock.now
        while host.openForm?.id == form.id, host.formWait != nil {
            if asked.duration(to: .now) >= Self.sheetLimit { return host.leaveForm() }
            guard await stays(form) else { return }
        }
    }

    /// A short step of the wait. False when the screen went away meanwhile (another tab, a page over it, back): nothing may
    /// come up over what is there now.
    private func stays(_ form: ModuleFormModel) async -> Bool {
        try? await Task.sleep(for: .milliseconds(8))
        guard Task.isCancelled else { return true }
        if host.openForm?.id == form.id { host.leaveForm() }
        return false
    }
}

/// A module's form in a sheet (DESIGN.md §8.9): ✕ and the title in the top bar with ✓ (the module's submit word is its
/// VoiceOver label), the form's description as the first card's header, the fields stacked inside their cards
/// (`FieldRow`), fields sealed to this iPhone in a card of their own, the module's problem at its field or above them.
/// ✕ with changes asks first. A form whose only field is a code to scan opens on the camera (`ScanFormView`). When the
/// module's answer names a confirmation (`TabActionResult.confirm`), the same sheet turns into it
/// (`ConfirmInPlaceView`); a pairing form answered without one waits a few seconds for it. A form with a field of a
/// newer contract says "Update the app" and sends nothing.
///
/// Its title, ✓, height and fields come together (`Gate`): until the form is read and its saved values are open, still
/// bars in the shape it had the last time.
struct ModuleFormSheet: View {
    let form: ModuleFormModel
    /// When the person tapped for it.
    let waitingSince: ContinuousClock.Instant?
    /// The form was read before the sheet rose: its title is there from the first frame, also while Face ID opens the
    /// saved values.
    @State private var hasTitle: Bool
    /// The tab's model takes the outcome: the module's answer closes the sheet.
    let finish: (ModuleFormModel.Outcome) async -> Void

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.scenePhase) private var scenePhase
    @State private var asksDiscard = false
    /// ✓ was pressed: the fields send (they drop the keyboard first).
    @State private var submits = 0

    init(form: ModuleFormModel, waitingSince: ContinuousClock.Instant?,
         finish: @escaping (ModuleFormModel.Outcome) async -> Void) {
        self.form = form
        self.waitingSince = waitingSince
        self.finish = finish
        _hasTitle = State(initialValue: form.form != nil)
    }

    /// The form is read, or cannot be, and its saved values are open.
    private var isSettled: Bool {
        (form.form != nil || form.loadError != nil) && form.sealedMode != .opening
    }

    /// The form's shape: its own once read, else the last time's.
    private var shape: FormShape {
        form.form == nil ? document.formShapes[form.formID] ?? .any : FormShape(form)
    }

    private var document: ModuleDocument { form.hub.document(of: form.moduleID) }

    var body: some View {
        Gate(isWhole: isSettled, waitingSince: waitingSince) { phase in
            stack(phase)
                .presentationDetents(detents(phase))
                // The scan layout's sheet is opaque, as the mockup draws it (a short glass sheet would show the tab
                // through).
                .modifier(OpaqueShortSheet(on: isScan(phase)))
        }
        // Unsaved changes, a submit on its way or a decision being made: no swipe away.
        // Opened values are wiped before the sheet goes, so it never goes by a swipe while it holds them.
        .interactiveDismissDisabled(form.isDirty && form.stage == .fields || form.saving || deciding
                                    || form.sealedMode == .prefilled)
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
        .onDisappear {
            form.closed()
            app.push.confirms.formGone(form.id)
        }
    }

    private func stack(_ phase: ScreenPhase) -> some View {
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
                    fields(phase)
                }
            }
            .navigationTitle(Text(verbatim: form.title))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // The sheet's title is never cut (R8): it wraps between ✕ and ✓, with no hyphenation.
                ToolbarItem(placement: .principal) {
                    if phase == .whole || hasTitle {
                        Text(verbatim: form.title)
                            .font(.headline)
                            .multilineTextAlignment(.center)
                            .lineLimit(3)
                            .minimumScaleFactor(0.85)
                            .noHyphenation()
                            .accessibilityAddTraits(.isHeader)
                    } else {
                        // The form may have a title of its own: the button's words are not put in its place.
                        SkeletonBar(width: 130, height: 14).accessibilityHidden(true)
                    }
                }
                // ✓ from the first frame, off while the form is read and opened.
                if showsSubmit(phase) {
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
    }

    private func isScan(_ phase: ScreenPhase) -> Bool {
        phase == .whole ? form.form?.scanLayoutField != nil : shape.isScan
    }

    /// The sheet's ✓: with the fields, and while they are read or opened (a scan layout has its own).
    private func showsSubmit(_ phase: ScreenPhase) -> Bool {
        guard form.stage == .fields else { return false }
        guard phase == .whole else { return !shape.isScan }
        return form.form != nil && form.weakened == nil && !form.pinsDropped && form.isDrawable
            && (form.deviceGate == nil || form.deviceGate == .ready) && form.scanField == nil
    }

    /// What the sheet shows: the fields (before them their place, in the same list), or why there are none.
    @ViewBuilder private func fields(_ phase: ScreenPhase) -> some View {
        if showsSubmit(phase) {
            ModuleFormFields(form: form, phase: phase, shape: shape, submits: submits) { await submit() }
                .onChange(of: phase == .whole, initial: true) { _, isWhole in if isWhole { keepShape() } }
        } else if phase != .whole {
            ScanBars(shows: phase == .bars)
        } else if form.form == nil {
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
                .onAppear { keepShape() }
                .errorAlert(Binding(get: { form.error }, set: { form.error = $0 }))
        }
    }

    /// The form's next opening has its bars in this shape.
    private func keepShape() { document.formShapes[form.formID] = shape }

    /// The scan layout's camera and its confirmation sit in a sheet 560 pt tall (the whole screen at the
    /// accessibility sizes, and for typing the code); every other form is a full sheet.
    private func detents(_ phase: ScreenPhase) -> Set<PresentationDetent> {
        guard isScan(phase), !typeSize.isAccessibilitySize else { return [.large] }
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
        // The sheet may show the confirmation it asks for: no banner for it over the tab meanwhile.
        if form.form?.pinsField != nil { app.push.confirms.formAsks(form.id, module: form.moduleID) }
        let outcome = await form.submit()
        if case .stays = outcome { app.push.confirms.formGone(form.id) }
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

/// The ✓ of a sheet's top bar (a module's form, the setup sheet): a white check on the accent's glass. While it can't be
/// pressed, the accent at 32 % under the glyph at 45 % (the system's disabled look is a grey circle, which reads as a
/// second ✕); while the sheet sends, a spinner in the glyph's place.
///
/// One toolbar item, drawn by hand in all its states: the system swaps the glass of two items, and it greys a disabled
/// toolbar button whatever its tint. VoiceOver still gets a dimmed button.
struct SheetConfirmItem: ToolbarContent {
    let enabled: Bool
    let busy: Bool
    /// Its VoiceOver label: the module's submit word, «Save», «Next».
    let label: String
    let id: String
    let action: () -> Void

    private var isReady: Bool { enabled && !busy }

    var body: some ToolbarContent {
        ToolbarItem(placement: .confirmationAction) {
            Button { if isReady { action() } } label: {
                ZStack {
                    if busy {
                        ProgressView().tint(.white)
                    } else {
                        Image(systemName: "checkmark")
                            .resizable()
                            .fontWeight(.semibold)
                            .scaledToFit()
                            .frame(width: 17, height: 17)
                            .foregroundStyle(.white.opacity(enabled ? 1 : 0.45))
                    }
                }
                .frame(width: 44, height: 44)
                .contentShape(.circle)
                .glassEffect(.regular.tint(Color.accentColor.opacity(enabled || busy ? 1 : 0.32)).interactive(isReady),
                             in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityRepresentation {
                Button(action: action) { Text(verbatim: label) }.disabled(!isReady)
            }
            .accessibilityIdentifier(busy ? "\(id).busy" : id)
        }
        .sharedBackgroundVisibility(.hidden)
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

/// What a form's list draws below the header: a run of plain fields, a run of fields sealed to the device, or one rich
/// field.
private enum FormChunk: Identifiable {
    case plain([FormField])
    case device([FormField])
    case rich(FormField)

    var id: String {
        switch self {
        case .plain(let fields), .device(let fields): fields.first?.key ?? ""
        case .rich(let field): field.key
        }
    }

    @MainActor static func of(_ form: ModuleFormModel) -> [FormChunk] {
        var out: [FormChunk] = []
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
}

/// A form's cards without their words, for its still bars. In memory only, from the last time it was open.
struct FormShape {
    enum Line { case field, datetime, area, segments, menu, people }

    struct Card {
        var lines: [Line]
        /// Its footer says where its values stay.
        var isSealed = false
    }

    /// It opens on the camera.
    var isScan = false
    var hasDescription = false
    /// An emoji tile and a title side by side on top.
    var hasHeader = false
    var cards: [Card]

    /// A form that was never open.
    static let any = FormShape(cards: [Card(lines: [.field, .field]), Card(lines: [.field])])
}

extension FormShape {
    @MainActor init(_ form: ModuleFormModel) {
        func line(_ field: FormField) -> Line {
            switch field.type {
            case .datetime: .datetime
            case .textarea: .area
            case .choice: form.options(field).count <= 3 ? .segments : .menu
            case .people: .people
            default: .field
            }
        }
        isScan = form.form?.scanLayoutField != nil
        hasDescription = form.formDescription != nil
        hasHeader = form.headerFields != nil
        cards = FormChunk.of(form).map { chunk in
            switch chunk {
            case .plain(let fields): Card(lines: fields.map(line))
            case .device(let fields): Card(lines: fields.map(line), isSealed: true)
            case .rich(let field): Card(lines: [line(field)])
            }
        }
    }
}

/// The still bars of a form's cards, at the sizes of its fields.
struct FormBars: View {
    let shape: FormShape

    var body: some View {
        if shape.hasHeader {
            Section {
                HStack(spacing: 18) {
                    RoundedRectangle(cornerRadius: 16, style: .continuous).fill(Color(.secondarySystemGroupedBackground))
                        .frame(width: 60, height: 60)
                    RoundedRectangle(cornerRadius: 12, style: .continuous).fill(Color(.secondarySystemGroupedBackground))
                        .frame(height: 48)
                }
                .padding(.horizontal, 4)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 0, trailing: 0))
            } header: {
                if shape.hasDescription { description }
            }
        }
        ForEach(Array(shape.cards.enumerated()), id: \.offset) { i, card in
            Section {
                ForEach(Array(card.lines.enumerated()), id: \.offset) { j, line in
                    FormBar(line: line, seed: i + j).asBars()
                        .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                }
            } header: {
                if i == 0, shape.hasDescription, !shape.hasHeader { description }
            } footer: {
                if card.isSealed { SealedFooter(mode: .plain).asBars() }
            }
        }
    }

    private var description: some View {
        Text(verbatim: "xxxxx xxxxx xxxxx xxxxx xxxxx").font(.subheadline).textCase(nil).asBars()
    }
}

/// One field's place: its label over its input, as `FieldRow` and `RichField` stack them.
struct FormBar: View {
    let line: FormShape.Line
    let seed: Int

    private var word: String { ["xxxxx xxxx", "xxxxx x", "xxxxx xxxxx x"][seed % 3] }
    private var label: some View { Text(verbatim: word).font(.subheadline) }

    var body: some View {
        Group {
            switch line {
            case .field:
                VStack(alignment: .leading, spacing: 2) {
                    label
                    Text(verbatim: word + " xxxxx").font(.body)
                }
            case .area:
                VStack(alignment: .leading, spacing: 2) {
                    label
                    Text(verbatim: word + " xxxxx").font(.body).lineLimit(3, reservesSpace: true)
                }
            case .datetime, .menu:
                HStack {
                    Text(verbatim: word)
                    Spacer(minLength: 12)
                    Text(verbatim: "xxxxx")
                }
                .font(.body)
                .frame(minHeight: 34)
            case .segments:
                VStack(alignment: .leading, spacing: 6) {
                    label
                    Capsule().fill(Color(.tertiarySystemFill)).frame(height: 32)
                }
            case .people:
                VStack(alignment: .leading, spacing: 8) {
                    label
                    HStack(spacing: 8) {
                        ForEach([96, 84], id: \.self) {
                            Capsule().fill(Color(.tertiarySystemFill)).frame(width: $0, height: 34)
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The scan layout's place: the viewfinder and the two lines under it.
private struct ScanBars: View {
    let shows: Bool

    var body: some View {
        VStack(spacing: 20) {
            if shows {
                RoundedRectangle(cornerRadius: 24, style: .continuous).fill(Color(.systemFill)).frame(height: 300)
                SkeletonBar(width: 210, height: 14)
                SkeletonBar(width: 150)
            }
        }
        .padding(.horizontal, 20)
        .padding(.top, 4)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .accessibilityHidden(true)
    }
}

/// The form's fields. A run of plain fields shares one card, a run of fields sealed to this iPhone has a card of its
/// own (its footer says where they stay), and a text area, a choice and a people field each have their own card; a
/// form that starts with an emoji and a text field shows them side by side. Every label is inside its card. Until all of
/// it is known, the same list holds the cards' still bars.
private struct ModuleFormFields: View {
    let form: ModuleFormModel
    let phase: ScreenPhase
    /// What the still bars look like.
    let shape: FormShape
    /// Grows with each press of the sheet's ✓.
    let submits: Int
    let submit: () async -> Void
    @State private var focus: String?

    /// Where the fields sealed to the device stand, as their card says it: while Face ID opens them once more («Open with
    /// Face ID»), what it said before.
    @State private var settledMode: SealedMode = .plain
    private var shownMode: SealedMode { form.sealedMode == .opening ? settledMode : form.sealedMode }

    private var chunks: [FormChunk] { FormChunk.of(form) }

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
                switch phase {
                case .blank: EmptyView()
                case .bars: FormBars(shape: shape)
                case .whole:
                    ForEach(Array(sections.enumerated()), id: \.element.id) { index, section in
                        sectionView(section, first: index == 0)
                    }
                }
            }
            .listSectionSpacing(20)
            .contentMargins(.top, 8, for: .scrollContent)
            .scrollDismissesKeyboard(.interactively)
            .scrollsFocusIntoView($focus)
            .allowsHitTesting(!form.saving)
            .onChange(of: form.problemCount) { reactToProblem(proxy) }
        }
        .accessibilityIdentifier(phase == .bars ? "form.skeleton" : "form.list")
        .sensoryFeedback(.error, trigger: form.problemCount)
        .errorAlert($form.error)
        // The keyboard goes down first: the sheet may close with the answer.
        .onChange(of: submits) {
            focus = nil
            Task { await submit() }
        }
        // An edit form opens on what it holds, with no keyboard; a new one on its first empty field.
        .onChange(of: phase == .whole, initial: true) { _, isWhole in
            if isWhole { focus = form.isEdit ? nil : firstEmptyTextKey }
        }
        .onChange(of: form.sealedMode, initial: true) { _, mode in if mode != .opening { settledMode = mode } }
    }

    /// The list's cards, in order: the form's problem, the module's notice, the emoji and title, then the fields.
    private enum Part: Identifiable {
        case problem(String)
        case notice(String)
        case header
        case chunk(FormChunk)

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
                SealedFooter(mode: shownMode)
            }
        }
    }

    @ViewBuilder private func chunkRows(_ chunk: FormChunk) -> some View {
        switch chunk {
        case .plain(let fields):
            ForEach(fields) { field in
                FieldRow(field: spec(field), value: binding(field), error: error(field), focus: $focus,
                         returnKey: next(after: field.key) == nil ? .done : .next,
                         onReturn: { focus = next(after: field.key) })
                    .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                    .id(field.key)
            }
        case .device(let fields):
            // A wipe makes these rows again (their undo stacks go with them); a cover hides them.
            ForEach(fields) { field in
                FieldRow(field: spec(field), value: binding(field), error: error(field), focus: $focus,
                         returnKey: next(after: field.key) == nil ? .done : .next,
                         onReturn: { focus = next(after: field.key) }, covered: form.cardCovered)
                    .id("\(field.key).\(form.wipeCount)")
                    .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                    .overlay { if form.cardCovered { SealedCover() } }
                    .accessibilityHidden(form.cardCovered)
            }
            if shownMode == .locked || shownMode == .fallback(.cancel) {
                Button { Task { await form.retryPrefill() } } label: {
                    Label { Text(L.Forms.prefillOpen) } icon: { Image(systemName: "faceid") }
                }
                .disabled(form.sealedMode == .opening)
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

    private func binding(_ field: FormField) -> Binding<String> {
        Binding(get: { form.values[field.key] ?? "" }, set: { form.enter($0, in: field) })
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
                EmojiTile(value: Binding(get: { form.values[emoji.key] ?? "" }, set: { form.enter($0, in: emoji) }),
                          label: form.label(emoji), identifier: "field.\(emoji.key)")
                    .padding(.trailing, 4)
                    .padding(.bottom, 4)
                TextField(text: Binding(get: { form.values[title.key] ?? "" }, set: { form.enter($0, in: title) }),
                          axis: .vertical) { Text(verbatim: form.label(title)) }
                    // As in `FieldRow`: a field that became a receiver's code is a new input.
                    .id(title.pinsReceiver)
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
        Binding(get: { form.values[field.key] ?? "" }, set: { form.enter($0, in: field) })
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
