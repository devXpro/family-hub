import HubKit
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// C3: a service's setup sheet, the module's own form (`SetupForm`), read afresh each time it opens: the family's
/// setup (the owner) or the person's own (a personal service). Its ✓ and its fields hang on one `ScreenPhase`, and one
/// list holds whatever there is to show.
struct SetupSheet: View {
    let card: ServiceCard
    let model: ServicesModel

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var form: SetupForm
    @State private var asksDiscard = false

    init(card: ServiceCard, model: ServicesModel) {
        self.card = card
        self.model = model
        _form = State(initialValue: SetupForm(card: card, hub: model.hub) { [model] in await model.setupChanged(card, $0) })
    }

    var body: some View {
        Gate(isWhole: form.state != nil || form.loadError != nil) { phase in
            NavigationStack {
                SetupFormView(form: form, phase: phase, close: close)
                    .navigationTitle(Text(L.Services.setupTitle(card.name)))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        // ✕, as on a module's form: with something typed it asks first.
                        ToolbarItem(placement: .cancellationAction) {
                            Button(role: .close) {
                                if form.isDirty { asksDiscard = true } else { dismiss() }
                            }
                            .accessibilityIdentifier("setup.close")
                            .confirmationDialog(Text(L.Forms.discardTitle), isPresented: $asksDiscard,
                                                titleVisibility: .visible) {
                                Button(role: .destructive) { dismiss() } label: { Text(L.Forms.discard) }
                                Button(role: .cancel) {} label: { Text(L.Forms.keepEditing) }
                            }
                        }
                    }
            }
        }
        .interactiveDismissDisabled(form.isDirty || form.saving)
        .task {
            guard form.state == nil else { return }
            await form.load()
        }
    }

    private func close(_ toast: LocalizedStringResource?) {
        if let toast { app.showToast(toast) }
        dismiss()
    }
}

/// The form's states in one list: still bars, an error, a finished stepped setup, or the step's fields.
private struct SetupFormView: View {
    let form: SetupForm
    let phase: ScreenPhase
    let close: (LocalizedStringResource?) -> Void
    @Environment(\.scenePhase) private var scenePhase
    @State private var focus: String?
    @State private var asksClear: SetupForm.Clearing?

    /// The step's fields are on screen.
    private var showsFields: Bool {
        phase == .whole && form.state != nil && !form.isFinishedSteps && form.isDrawable
    }

    /// The sheet has a ✓: with fields to send, and before they are read unless the service is known to have none to show
    /// (a finished stepped setup). A step of only codes has «Check» in its place.
    private var showsSubmit: Bool { phase == .whole ? showsFields && !form.isWaiting : !form.looksFinished }

    var body: some View {
        @Bindable var form = form
        List {
            switch phase {
            case .blank: EmptyView()
            case .bars: bars
            case .whole: loaded
            }
        }
        .listSectionSpacing(20)
        .contentMargins(.top, 8, for: .scrollContent)
        .scrollDismissesKeyboard(.interactively)
        .scrollsFocusIntoView($focus)
        .allowsHitTesting(!form.saving)
        .accessibilityIdentifier(phase == .bars ? "setup.skeleton" : "setup.list")
        .toolbar {
            if showsSubmit {
                // ✓: «Save», or «Next» on a step that is not the last (its VoiceOver label).
                SheetConfirmItem(enabled: form.canSubmit, busy: form.saving,
                                 label: String(localized: (form.at?.isLast ?? true) ? L.Services.save : L.next),
                                 id: "setup.submit") {
                    focus = nil
                    Task { await submit() }
                }
            }
        }
        // The first field of each step takes the keyboard.
        .onChange(of: showsFields ? form.at?.step.id ?? "" : nil, initial: true) { _, step in
            if step != nil { focus = form.typedFields.first?.key }
        }
        // A step of only codes is read again every few seconds while it shows.
        .task(id: waitKey) { await waitLoop() }
        .errorAlert($form.error)
    }

    /// The place of the fields, under the words that are always there.
    @ViewBuilder private var bars: some View {
        if form.looksFinished {
            Section { BarRows(count: 1) }
        } else {
            Section {
                ForEach(0..<2, id: \.self) {
                    FormBar(line: .field, seed: $0).asBars()
                        .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                }
            } header: {
                Text(L.Services.setupText).font(.subheadline).textCase(nil).asBars()
            } footer: {
                Text(L.Services.setupFooter).asBars()
            }
        }
        if form.looksConfigured { Section { BarRows(count: 1, tile: nil) } }
    }

    @ViewBuilder private var loaded: some View {
        if form.state == nil {
            if let error = form.loadError {
                ErrorStateView(error: error) { Task { await form.load() } }
                    .listRowBackground(Color.clear)
            }
        } else if form.isFinishedSteps {
            Section {
                Label {
                    Text(form.card.isPersonal ? L.Services.donePerson : L.Services.done)
                        .font(.subheadline)
                } icon: {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                }
            }
            clearSection
        } else if !form.isDrawable {
            // A field of a newer contract: nothing is drawn, nothing is sent.
            UpdateAppView()
                .listRowBackground(Color.clear)
        } else {
            fields
        }
    }

    /// What the waiting step's reads hang on: the step, the app in the foreground, and reads that have not stopped
    /// after failing. Any change ends the loop (a new step, the background, «Couldn't refresh»); the sheet's closing does
    /// too, as the view goes. «Retry» starts it again.
    private var waitKey: String? {
        guard showsFields, form.isWaiting, !form.readsStopped, scenePhase == .active else { return nil }
        return form.at?.step.id
    }

    /// Reads the waiting step again every `SetupForm.waitSeconds` until the task is cancelled; at once when the step
    /// shows again after a while (back from the background).
    private func waitLoop() async {
        guard waitKey != nil else { return }
        var first = true
        while !Task.isCancelled {
            if !(first && form.isReadDue) {
                try? await Task.sleep(for: .seconds(SetupForm.waitSeconds))
            }
            first = false
            if Task.isCancelled { return }
            await form.reread()
        }
    }

    /// The intro, and a stepped setup's step line and note: the header of the fields' card.
    private var intro: some View {
        VStack(alignment: .leading, spacing: 12) {
            // About what is typed: a step of only codes has nothing to type.
            if !form.isWaiting {
                Text(L.Services.setupText)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
            if let at = form.at {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L.Services.setupStep(at.index + 1, at.total))
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.secondary)
                    if let note = form.note {
                        Text(verbatim: note)
                            .font(.subheadline)
                            .foregroundStyle(Color.primary)
                    }
                }
            }
        }
        .textCase(nil)
    }

    @ViewBuilder private var fields: some View {
        if let problem = form.problem {
            Section {
                Label {
                    Text(verbatim: problem).font(.subheadline)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
                .accessibilityAddTraits(.isStaticText)
            } header: {
                intro
            }
        }
        Section {
            ForEach(form.fields) { field in
                if field.type == .code {
                    SetupCodeRow(label: SetupForm.label(field), code: form.code(field), key: field.key)
                        .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                        .id(field.key)
                } else {
                    FieldRow(field: FieldSpec(key: field.key, label: SetupForm.label(field), type: field.type,
                                              required: field.required, autocomplete: field.autocomplete,
                                              isSet: field.set, help: SetupForm.help(field),
                                              context: "setup.\(form.card.id).\(field.key)"),
                             value: binding(field.key),
                             error: form.missing.contains(field.key) ? Text(L.Services.required)
                                 : form.tooLong.contains(field.key) ? Text(L.Services.sealedLong) : nil,
                             focus: $focus,
                             returnKey: next(after: field.key) == nil ? .done : .next,
                             onReturn: { focus = next(after: field.key) })
                        .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 20))
                        .id(field.key)
                }
            }
        } header: {
            if form.problem == nil { intro }
        } footer: {
            // A step that is not the last saves nothing yet: the service checks what was typed on the next one.
            if !form.isWaiting {
                Text((form.at?.isLast ?? true) ? L.Services.setupFooter : L.Services.setupFooterNext)
            } else if !form.readsStopped {
                Text(L.Services.setupWaiting)
            }
        }
        .id(form.at?.step.id ?? "")
        if form.isWaiting { checkSection }
        clearSection
    }

    /// "Check" of a waiting step: reads the setup again now (a GET). Once the step's own reads stopped after failing,
    /// «Couldn't refresh» above «Retry», which does the same.
    private var checkSection: some View {
        Section {
            if form.readsStopped {
                Label {
                    Text(L.Services.setupRefreshFailed).font(.subheadline)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
                .accessibilityAddTraits(.isStaticText)
                .accessibilityIdentifier("setup.refreshFailed")
            }
            let title = form.readsStopped ? L.retry : L.Services.setupCheck
            Button {
                Task { await form.check() }
            } label: {
                HStack {
                    Spacer()
                    if form.saving { ProgressView() } else { Text(title) }
                    Spacer()
                }
            }
            .disabled(!form.canCheck)
            .accessibilityLabel(Text(title))
            .accessibilityIdentifier(form.readsStopped ? "setup.retry" : "setup.check")
        }
    }

    /// The field the return key moves to after `key`; nil after the last.
    private func next(after key: String) -> String? {
        let keys = form.typedFields.filter { $0.type != .datetime }.map(\.key)
        guard let i = keys.firstIndex(of: key), i + 1 < keys.count else { return nil }
        return keys[i + 1]
    }

    /// «Сбросить настройку» / «Выйти» of a configured setup, «Начать заново» halfway through a stepped one.
    @ViewBuilder private var clearSection: some View {
        if form.offersReset {
            let how: SetupForm.Clearing = form.card.isPersonal ? .signOut : .reset
            Section {
                Button(role: .destructive) { asksClear = how } label: {
                    centred(form.card.isPersonal ? L.Services.signOut : L.Services.reset)
                }
                .disabled(form.clearing)
                .confirmationDialog(confirmTitle(how), isPresented: asking(how), titleVisibility: .visible) {
                    Button(role: .destructive) { Task { await clear(how) } } label: {
                        Text(form.card.isPersonal ? L.Services.signOut : L.Services.reset)
                    }
                    Button(role: .cancel) {} label: { Text(L.cancel) }
                } message: {
                    Text(form.card.isPersonal ? L.Services.signOutText : L.Services.resetText)
                }
            }
        } else if form.offersStartOver {
            Section {
                Button { Task { await clear(.startOver) } } label: {
                    centred(L.Services.startOver).foregroundStyle(Color.accentColor)
                }
                .disabled(form.clearing)
            }
        }
    }

    private func centred(_ title: LocalizedStringResource) -> some View {
        HStack {
            Spacer()
            if form.clearing { ProgressView() } else { Text(title) }
            Spacer()
        }
    }

    private func confirmTitle(_ how: SetupForm.Clearing) -> Text {
        let name = ServicesFormat.quote(form.card.name)
        return Text(how == .signOut ? L.Services.signOutConfirm(name) : L.Services.resetConfirm(name))
    }

    private func asking(_ how: SetupForm.Clearing) -> Binding<Bool> {
        Binding(get: { asksClear == how }, set: { if !$0 { asksClear = nil } })
    }

    private func binding(_ key: String) -> Binding<String> {
        Binding(get: { form.values[key] ?? "" }, set: { form.values[key] = $0 })
    }

    private func submit() async {
        switch await form.submit() {
        case .saved: close(L.Services.saved)
        case .nothingToSend: close(nil)
        case .stays: break
        }
    }

    private func clear(_ how: SetupForm.Clearing) async {
        guard await form.clear(how), let words = form.clearedWords(how) else { return }
        close(words)
    }
}

/// A `code` field of a setup step: its label, then the module's code, large and monospaced, with a Copy button and Copy
/// in its context menu, the only ways to copy it (the text is not selectable: the system's Copy would keep it with no
/// expiry). A copy turns the button into a green check for 2 s (as the invite link's, since the app's
/// capsule shows under the sheet), with a light haptic, and VoiceOver hears «Copied». VoiceOver reads the code one
/// character at a time. While the module has not given it, a spinner says it is on its way.
struct SetupCodeRow: View {
    let label: String
    let code: String?
    let key: String
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(verbatim: label)
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            if let code {
                HStack(alignment: .center, spacing: 12) {
                    Text(verbatim: code)
                        .font(.system(.title, design: .monospaced, weight: .semibold))
                        .kerning(2)
                        .lineLimit(2)
                        .minimumScaleFactor(0.6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityLabel(Text(verbatim: label))
                        .accessibilityValue(Text(verbatim: code).speechSpellsOutCharacters())
                        .accessibilityIdentifier("setup.code.\(key)")
                    Button(action: copy) {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(.body.weight(.medium))
                            .foregroundStyle(copied ? Color.green : Color.accentColor)
                            .contentTransition(.symbolEffect(.replace))
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel(Text(L.copy))
                    .accessibilityValue(copied ? Text(L.copied) : Text(verbatim: ""))
                    .accessibilityIdentifier("setup.code.\(key).copy")
                }
                .contextMenu {
                    Button(action: copy) { Label { Text(L.copy) } icon: { Image(systemName: "doc.on.doc") } }
                }
                .sensoryFeedback(.impact(weight: .light), trigger: copied) { _, new in new }
            } else {
                HStack(spacing: 10) {
                    ProgressView()
                    Text(L.Services.setupCodePending)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
                // The code's own height: its Copy button's.
                .frame(minHeight: 44)
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("setup.code.\(key).pending")
            }
        }
    }

    private func copy() {
        guard let code else { return }
        // The code is short-lived: the clipboard lets it go after 10 minutes, and keeps it on this iPhone (Universal
        // Clipboard would hand it to the person's other Apple devices, which may be the very device that asks for it).
        UIPasteboard.general.setItems([[UTType.utf8PlainText.identifier: code]],
                                      options: [.expirationDate: Date().addingTimeInterval(600), .localOnly: true])
        copied = true
        UIAccessibility.post(notification: .announcement, argument: String(localized: L.copied))
        Task {
            try? await Task.sleep(for: .seconds(2))
            copied = false
        }
    }
}
