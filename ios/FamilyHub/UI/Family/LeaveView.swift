import Foundation
import HubKit
import Observation
import SwiftUI

/// «Delete my account»: the person deletes themselves (`DELETE /api/me`, the gatekeeper's `self_delete`). Their
/// passkeys, sessions, devices and connections on this hub go; the family and its data stay. The logic of the sheet:
/// the hub's word on whether it may be done, the name to type, the step-up and the call, and the 409 that can arrive
/// in answer (another owner left meanwhile).
@Observable
@MainActor
final class LeaveModel {
    let hub: ActiveHub
    let family: FamilyModel
    var typed = ""
    private(set) var busy = false
    /// A refusal the hub answered to the DELETE since the account was read; it replaces what the account said.
    private(set) var refused: SelfDelete?
    var error: (any Error)?
    /// Called when the person is gone (the app forgets the hub and shows the farewell). Set by the sheet.
    var onLeft: (@MainActor () async -> Void)?

    init(hub: ActiveHub, family: FamilyModel) {
        self.hub = hub
        self.family = family
    }

    /// What the hub says about the person deleting themselves now; nil when it does not offer it.
    var state: SelfDelete? { refused ?? family.account?.selfDelete }

    var familyName: String { family.account?.name ?? hub.me?.account.name ?? hub.saved.name }

    /// The person's own name: what the hub wants typed.
    var name: String { hub.me?.person.name ?? "" }

    /// The typed name equals the person's own (case sensitive, trimmed, as the hub checks it).
    var matches: Bool { !name.isEmpty && typed.trimmingCharacters(in: .whitespacesAndNewlines) == name }

    /// The last owner may delete the whole family instead.
    var offersDeleteAll: Bool { state == .lastOwner && hub.isOwner }

    /// Deletes the person's account (step-up). A 409 switches the sheet to the refusal's explanation.
    func leave() async {
        guard state == .allowed, matches, !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        let confirm = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try await hub.call(stepUp: L.Family.stepUpLeave) { try await $0.deleteMe(confirm: confirm) }
            await onLeft?()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .lastOwner || error.code == .superadmin {
            refused = error.code == .lastOwner ? .lastOwner : .superadmin
            await family.load()
        } catch {
            self.error = error
        }
    }
}

/// The sheet behind F1's «Delete my account» row: the form while the hub allows it, else why not.
struct LeaveSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var appModel
    @State private var model: LeaveModel
    /// «Delete everything» of the last owner's explanation: the sheet closes and the family's deletion page opens.
    let onDeleteEverything: () -> Void
    @FocusState private var focused: Bool

    init(hub: ActiveHub, family: FamilyModel, onDeleteEverything: @escaping () -> Void) {
        _model = State(initialValue: LeaveModel(hub: hub, family: family))
        self.onDeleteEverything = onDeleteEverything
    }

    var body: some View {
        NavigationStack {
            Group {
                switch model.state {
                case .allowed: form
                case .lastOwner: refusal(L.Family.leaveLastOwner(model.familyName))
                case .superadmin: refusal(L.Family.leaveSuperadmin)
                case nil: Color.clear
                }
            }
            .navigationTitle(Text(L.Family.leaveRow))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                        .disabled(model.busy)
                        .accessibilityIdentifier("leave.cancel")
                }
            }
            .errorAlert($model.error)
        }
        .presentationDetents([.large])
        .interactiveDismissDisabled(model.busy)
        .task {
            model.onLeft = { [appModel] in await appModel.personLeft() }
            #if DEBUG
            if FamilyDebug.has("leave-typed") { model.typed = model.name }
            #endif
        }
        // A hub that stops offering it closes the sheet.
        .onChange(of: model.state) { _, state in
            if state == nil { dismiss() }
        }
    }

    private var form: some View {
        List {
            Section {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.title2)
                        .foregroundStyle(.red)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L.Family.leaveHeadline(model.familyName)).font(.headline)
                        Text(L.Family.leaveText).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
            }
            Section {
                TextField(text: $model.typed) { Text(verbatim: model.name) }
                    .focused($focused)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("leave.field")
            } header: {
                Text(L.Family.leaveType(model.name))
            }
            Section {
                Button(role: .destructive) { Task { await model.leave() } } label: {
                    HStack(spacing: 8) {
                        if model.busy { ProgressView() }
                        Text(L.Family.leaveButton).font(.headline)
                    }
                    .frame(maxWidth: .infinity, minHeight: 30)
                    .foregroundStyle(Color.white)
                }
                .buttonStyle(.glassProminent)
                .tint(.red)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
                .disabled(!model.matches || model.busy)
                .accessibilityIdentifier("leave.button")
            } footer: {
                Text(L.Family.deleteFootnote).frame(maxWidth: .infinity)
            }
        }
        .scrollDismissesKeyboard(.interactively)
    }

    /// Why the account can't be deleted from here, and for the last owner the way out.
    private func refusal(_ text: LocalizedStringResource) -> some View {
        List {
            Section {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "info.circle.fill")
                        .font(.title2)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text(text).font(.callout)
                        .accessibilityIdentifier("leave.explanation")
                }
            }
            Section {
                if model.offersDeleteAll {
                    Button(role: .destructive) {
                        dismiss()
                        onDeleteEverything()
                    } label: {
                        Text(L.Family.deleteConfirm).font(.headline)
                            .frame(maxWidth: .infinity, minHeight: 30)
                            .foregroundStyle(Color.white)
                    }
                    .buttonStyle(.glassProminent)
                    .tint(.red)
                    .accessibilityIdentifier("leave.deleteAll")
                }
                Button { dismiss() } label: {
                    Text(L.close).font(.headline).frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.glass)
                .accessibilityIdentifier("leave.close")
            }
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
        }
    }
}
