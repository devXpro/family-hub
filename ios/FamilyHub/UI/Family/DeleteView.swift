import Foundation
import HubKit
import Observation
import SwiftUI

/// F12's logic: «Удалить всё». The owner types the family's name; the hub asks every service to erase the family's data
/// (a service that fails keeps the family until a retry works), then deletes the family.
@Observable
@MainActor
final class DeleteModel {
    let hub: ActiveHub
    let family: FamilyModel
    var typed = ""
    private(set) var busy = false
    /// A service failed or another refusal: shown in a card, and the button says «Повторить».
    private(set) var failure: LocalizedStringResource?
    var error: (any Error)?
    /// Called when the family is gone (the app shows the farewell). Set by the screen.
    var onDeleted: (@MainActor () async -> Void)?

    init(hub: ActiveHub, family: FamilyModel) {
        self.hub = hub
        self.family = family
    }

    var familyName: String { family.account?.name ?? hub.me?.account.name ?? "" }

    /// The typed name equals the family's.
    var matches: Bool { !familyName.isEmpty && typed.trimmingCharacters(in: .whitespacesAndNewlines) == familyName }

    /// The services that erase the family's data: the enabled ones.
    var modules: [AccountModule] { (family.account?.modules ?? []).filter(\.enabled) }

    var isRetry: Bool { failure != nil }

    /// Deletes the family (step-up). `502 upstream` names the service that failed (or `not_deployed`).
    func delete() async {
        guard matches else { return }
        busy = true
        failure = nil
        error = nil
        defer { busy = false }
        let confirm = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try await hub.call(stepUp: L.Family.stepUpDeleteAll) { try await $0.deleteAccount(confirm: confirm) }
            await onDeleted?()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .upstream {
            let module = modules.first { $0.id == error.module }?.name ?? error.module ?? ""
            failure = error.reason == "not_deployed" ? L.Family.deleteNotDeployed(module) : L.Family.deleteUpstream(module)
        } catch {
            self.error = error
        }
    }
}

/// F12 «Удалить всё»: what goes, the name to type, and the destructive button.
struct DeleteView: View {
    let hub: ActiveHub
    let family: FamilyModel
    @Environment(AppModel.self) private var appModel
    @State private var model: DeleteModel
    @FocusState private var focused: Bool

    init(hub: ActiveHub, family: FamilyModel) {
        self.hub = hub
        self.family = family
        _model = State(initialValue: DeleteModel(hub: hub, family: family))
    }

    var body: some View {
        Group {
            if !hub.isOwner {
                ContentUnavailableView {
                    Label { Text(L.error(.forbidden)) } icon: { Image(systemName: "lock.fill") }
                }
            } else {
                content
            }
        }
        .navigationTitle(Text(L.Family.delete))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            if family.account == nil { await family.load() }
            model.onDeleted = { [appModel] in await appModel.accountDeleted() }
            if FamilyDebug.has("delete-typed") || FamilyDebug.has("delete-error") { model.typed = model.familyName }
            if FamilyDebug.has("delete-error") { await model.delete() }
        }
        .errorAlert($model.error)
    }

    private var content: some View {
        List {
            Section {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.title2)
                        .foregroundStyle(.red)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L.Family.deleteTitle(model.familyName)).font(.headline)
                        Text(L.Family.deleteText).font(.subheadline).foregroundStyle(.secondary)
                        if hub.isSuperadmin {
                            Text(L.Family.deleteSuperadmin).font(.subheadline).foregroundStyle(.orange)
                        }
                    }
                }
            }
            if !model.modules.isEmpty {
                Section {
                    ForEach(model.modules) { module in
                        HStack(spacing: 12) {
                            ModuleStandInTile(id: module.id)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: module.name)
                                Text(L.Family.deleteModuleData).font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                    }
                } header: {
                    Text(L.Family.deleteModules)
                }
            }
            Section {
                TextField(model.familyName, text: $model.typed)
                    .focused($focused)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } header: {
                Text(L.Family.deleteType(model.familyName))
            }
            if let failure = model.failure {
                Section {
                    Text(failure).font(.subheadline)
                }
            }
            Section {
                Button(role: .destructive) { Task { await model.delete() } } label: {
                    HStack(spacing: 8) {
                        if model.busy { ProgressView() }
                        Text(model.isRetry ? L.retry : L.Family.deleteConfirm).font(.headline)
                    }
                    .frame(maxWidth: .infinity, minHeight: 30)
                    .foregroundStyle(Color.white)
                }
                .buttonStyle(.glassProminent)
                .tint(.red)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
                .disabled(!model.matches || model.busy)
            } footer: {
                Text(L.Family.deleteFootnote).frame(maxWidth: .infinity)
            }
        }
        .scrollDismissesKeyboard(.interactively)
    }
}

/// A service's tile until the Services tab's icon tile lands: its colour from the web's palette and a blocks glyph.
struct ModuleStandInTile: View {
    let id: String

    var body: some View {
        IconTile(symbol: "square.grid.2x2.fill", color: Color(tile: TilePalette.color(for: id)))
    }
}

/// F13: the family is gone. Full screen, outside the tabs; «Закрыть» goes to the next saved hub, else to the welcome.
struct FarewellView: View {
    @Environment(AppModel.self) private var appModel

    var body: some View {
        VStack(spacing: 20) {
            Spacer()
            Image(systemName: "heart.slash")
                .font(.system(size: 56, weight: .light))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            VStack(spacing: 8) {
                Text(L.Family.farewellTitle).font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(L.Family.farewellText).font(.callout).foregroundStyle(.secondary)
            }
            .multilineTextAlignment(.center)
            Spacer()
            Button { Task { await appModel.closeFarewell() } } label: {
                Text(L.close).font(.headline).frame(maxWidth: .infinity, minHeight: 30)
            }
            .buttonStyle(.glass)
            .controlSize(.large)
        }
        .padding(.horizontal, 24)
        .padding(.bottom, 8)
        .frame(maxWidth: 420)
        .frame(maxWidth: .infinity)
        .background(Color(.systemBackground))
        .interactiveDismissDisabled()
    }
}
