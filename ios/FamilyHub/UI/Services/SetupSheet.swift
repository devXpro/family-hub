import HubKit
import SwiftUI

/// C3: a service's setup sheet, the module's own form (`SetupForm`), read afresh each time it opens: the family's
/// setup (the owner) or the person's own (a personal service).
struct SetupSheet: View {
    let card: ServiceCard
    let model: ServicesModel

    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var form: SetupForm?
    @State private var asksDiscard = false

    var body: some View {
        NavigationStack {
            Group {
                if let form {
                    SetupFormView(form: form, close: close)
                } else {
                    LoadingRows(count: 2)
                }
            }
            .navigationTitle(Text(L.Services.setupTitle(card.name)))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // ✕, as on a module's form: with something typed it asks first.
                ToolbarItem(placement: .cancellationAction) {
                    Button(role: .close) {
                        if form?.isDirty == true { asksDiscard = true } else { dismiss() }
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
        .interactiveDismissDisabled(form?.isDirty == true || form?.saving == true)
        .task {
            guard form == nil else { return }
            let form = SetupForm(card: card, hub: hub) { [model] state in await model.setupChanged(card, state) }
            self.form = form
            await form.load()
        }
    }

    private func close(_ toast: LocalizedStringResource?) {
        if let toast { app.showToast(toast) }
        dismiss()
    }
}

/// The form's states: loading, an error, a finished stepped setup, or the step's fields.
private struct SetupFormView: View {
    let form: SetupForm
    let close: (LocalizedStringResource?) -> Void
    @State private var focus: String?
    @State private var asksClear: SetupForm.Clearing?

    var body: some View {
        @Bindable var form = form
        Group {
            if form.state == nil {
                if let error = form.loadError {
                    ErrorStateView(error: error) { Task { await form.load() } }
                } else {
                    LoadingRows(count: 2)
                }
            } else if form.isFinishedSteps {
                List {
                    Section {
                        Label {
                            Text(form.card.isPersonal ? L.Services.donePerson : L.Services.done)
                                .font(.subheadline)
                        } icon: {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                        }
                    }
                    clearSection
                }
            } else if !form.isDrawable {
                // A field of a newer contract: nothing is drawn, nothing is sent.
                UpdateAppView()
            } else {
                fieldsList
                    .toolbar {
                        // ✓: «Save», or «Next» on a step that is not the last (its VoiceOver label).
                        ToolbarItem(placement: .confirmationAction) {
                            if form.saving {
                                ProgressView().accessibilityIdentifier("setup.saving")
                            } else {
                                Button(role: .confirm) { Task { await submit() } }
                                    .disabled(!form.canSubmit)
                                    .accessibilityLabel(Text((form.at?.isLast ?? true) ? L.Services.save : L.next))
                                    .accessibilityIdentifier("setup.submit")
                            }
                        }
                    }
            }
        }
        .errorAlert($form.error)
        .calmAnimation(value: form.at?.index)
    }

    /// The intro, and a stepped setup's step line and note: the header of the fields' card.
    private var intro: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(L.Services.setupText)
                .font(.subheadline)
                .foregroundStyle(.secondary)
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

    private var fieldsList: some View {
        List {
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
            } header: {
                if form.problem == nil { intro }
            } footer: {
                Text(L.Services.setupFooter)
            }
            .id(form.at?.step.id ?? "")
            clearSection
        }
        .listSectionSpacing(20)
        .contentMargins(.top, 8, for: .scrollContent)
        .scrollDismissesKeyboard(.interactively)
        .scrollsFocusIntoView($focus)
        .disabled(form.saving)
        .accessibilityIdentifier("setup.list")
        .onAppear { focus = form.fields.first?.key }
        .onChange(of: form.at?.step.id) { focus = form.fields.first?.key }
    }

    /// The field the return key moves to after `key`; nil after the last.
    private func next(after key: String) -> String? {
        let keys = form.fields.filter { $0.type != .datetime }.map(\.key)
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
