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
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                }
            }
        }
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
    @FocusState private var focus: String?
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
            } else {
                fieldsList
                    .safeAreaInset(edge: .bottom) {
                        PrimaryButton(title: (form.at?.isLast ?? true) ? L.Services.save : L.next,
                                      busy: form.saving) {
                            Task { await submit() }
                        }
                        .padding(.horizontal, 20)
                        .padding(.bottom, 8)
                    }
            }
        }
        .errorAlert($form.error)
        .animation(.smooth, value: form.at?.index)
    }

    private var fieldsList: some View {
        List {
            // The intro, and a stepped setup's step line and note, as the header of the first section.
            Section {
            } header: {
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
            if let problem = form.problem {
                Section {
                    Label {
                        Text(verbatim: problem).font(.subheadline)
                    } icon: {
                        Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.orange)
                    }
                    .accessibilityAddTraits(.isStaticText)
                }
            }
            Section {
                ForEach(form.fields) { field in
                    SetupFieldRow(field: field, value: binding(field.key),
                                  error: form.missing.contains(field.key) ? L.Services.required
                                      : form.tooLong.contains(field.key) ? L.Services.sealedLong : nil,
                                  focus: $focus)
                }
            } footer: {
                Text(L.Services.setupFooter)
            }
            .id(form.at?.step.id ?? "")
            clearSection
        }
        .onAppear { focus = form.fields.first?.key }
        .onChange(of: form.at?.step.id) { focus = form.fields.first?.key }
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

/// One field of a module's setup: its label in the app's language and the «необязательно» badge, the field by type
/// (text; secret with a show button; sealed, kept away from AutoFill and password managers, with its hint), the
/// placeholder of a value the service keeps, and the field's problem.
private struct SetupFieldRow: View {
    let field: SetupField
    @Binding var value: String
    let error: LocalizedStringResource?
    var focus: FocusState<String?>.Binding
    @State private var shows = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(verbatim: SetupForm.label(field))
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary)
                if !field.required {
                    Text(L.Services.optional)
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Capsule().fill(Color(.tertiarySystemFill)))
                }
            }
            HStack {
                input
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .focused(focus, equals: field.key)
                    .accessibilityLabel(Text(verbatim: SetupForm.label(field)))
                if field.type != .text {
                    Button { shows.toggle() } label: {
                        Image(systemName: shows ? "eye.slash" : "eye")
                    }
                    .buttonStyle(.borderless)
                    .foregroundStyle(.secondary)
                    .accessibilityLabel(Text(shows ? L.Services.hide : L.Services.show))
                }
            }
            if let error {
                Text(error).font(.footnote).foregroundStyle(.red)
            } else if field.type == .sealed {
                Label { Text(L.Services.sealedHint) } icon: { Image(systemName: "lock.fill") }
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 4)
    }

    private var placeholder: Text {
        field.set ? Text(L.Services.placeholderSet) : Text(verbatim: "")
    }

    @ViewBuilder private var input: some View {
        switch field.type {
        case .text:
            TextField(text: $value, prompt: placeholder) { Text(verbatim: SetupForm.label(field)) }
                .textContentType(nil)
        case .secret:
            if shows {
                TextField(text: $value, prompt: placeholder) { Text(verbatim: SetupForm.label(field)) }
                    .textContentType(nil)
            } else {
                SecureField(text: $value, prompt: placeholder) { Text(verbatim: SetupForm.label(field)) }
                    .textContentType(nil)
            }
        case .sealed:
            // A sealed value never meets AutoFill or a password manager: they would fill in the hub's own sign-in, or
            // save the value under the hub's address. `.oneTimeCode` keeps the Passwords bar away from a secure field.
            if shows {
                TextField(text: $value, prompt: placeholder) { Text(verbatim: SetupForm.label(field)) }
                    .textContentType(.oneTimeCode)
            } else {
                SecureField(text: $value, prompt: placeholder) { Text(verbatim: SetupForm.label(field)) }
                    .textContentType(.oneTimeCode)
            }
        }
    }
}
