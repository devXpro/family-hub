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

/// The form's fields and its submit button.
private struct ModuleFormFields: View {
    let form: ModuleFormModel
    let finish: (ModuleFormModel.Outcome) async -> Void
    @FocusState private var focus: String?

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
            Section {
                ForEach(form.fields) { field in
                    // A receiver's code is only what the person scans or types: no AutoFill suggestion for it.
                    FieldRow(field: FieldSpec(key: field.key, label: form.label(field), type: field.type,
                                              required: field.required,
                                              autocomplete: field.pinsReceiver ? nil : field.autocomplete,
                                              sealedToDevice: field.sealsToDevice, scansQR: field.scansQR),
                             value: binding(field.key), error: error(field), focus: $focus)
                }
            }
        }
        .scrollsFocusIntoView($focus)
        .accessibilityIdentifier("form.list")
        .errorAlert($form.error)
        .keyboardSafeBottomBar {
            Button { Task { await submit() } } label: {
                HStack(spacing: 8) {
                    if form.saving {
                        ProgressView()
                    } else if let title = form.submitTitle {
                        Text(verbatim: title)
                    } else {
                        Text(L.Services.save)
                    }
                }
                .font(.headline)
                .frame(maxWidth: .infinity, minHeight: 30)
                .onAccent()
            }
            .accentFilledButton()
            .controlSize(.large)
            .disabled(!form.canSubmit)
            .accessibilityIdentifier("form.submit")
            .padding(.horizontal, 20)
            .padding(.bottom, 8)
        }
        .onAppear { focus = form.fields.first { $0.type != .datetime }?.key }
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
