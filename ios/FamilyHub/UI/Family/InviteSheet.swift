import HubKit
import Observation
import SwiftUI

/// F2's logic: the invitee's name (1–40 characters), then the one-time link. Family Hub has no permission catalog and
/// no co-owners, so the web's sheet asks only for the name.
@Observable
@MainActor
final class InviteModel {
    static let maxLength = 40

    let hub: ActiveHub
    var name = ""
    private(set) var created: CreatedLink?
    private(set) var busy = false
    /// Shown under the name field: the web's «Заполните это поле» or the hub's refusal.
    private(set) var error: String?
    /// The name the link was made for (the field may change after).
    private(set) var madeFor = ""

    init(hub: ActiveHub) {
        self.hub = hub
    }

    var trimmed: String { String(name.trimmingCharacters(in: .whitespacesAndNewlines).prefix(Self.maxLength)) }

    /// Makes the invite (the owner's step-up first). A refusal stays under the name field.
    func create() async {
        let name = trimmed
        guard !name.isEmpty else {
            error = String(localized: L.Family.formRequired)
            return
        }
        busy = true
        error = nil
        defer { busy = false }
        do {
            created = try await hub.call(stepUp: L.Family.stepUpInvite) { try await $0.createInvite(InviteRequest(name: name)) }
            madeFor = name
            // Under the sheet: the list has the invite when the sheet goes.
            Task { await hub.data.refresh(.family, maxAge: .zero) }
        } catch is CancellationError {
        } catch {
            self.error = ErrorWords.text(for: error)
        }
    }
}

/// F2: invite a person (a sheet).
struct InviteSheet: View {
    let hub: ActiveHub
    /// Called when the sheet closes after a link was made (the people list is read again).
    let onClose: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var model: InviteModel
    @FocusState private var focused: Bool

    init(hub: ActiveHub, onClose: @escaping () -> Void) {
        self.hub = hub
        self.onClose = onClose
        _model = State(initialValue: InviteModel(hub: hub))
    }

    var body: some View {
        NavigationStack {
            Group {
                if let link = model.created {
                    linkStep(link)
                } else {
                    nameStep
                }
            }
            .navigationTitle(Text(L.Family.inviteTitle))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if model.created == nil {
                    ToolbarItem(placement: .cancellationAction) {
                        Button { dismiss() } label: { Text(L.cancel) }
                    }
                }
            }
        }
        .presentationDetents([.large])
        .onDisappear { if model.created != nil { onClose() } }
        .task {
            if FamilyDebug.has("invite-link"), model.created == nil {
                model.name = "Carlos"
                await model.create()
            }
        }
    }

    private var nameStep: some View {
        Form {
            Section {
                TextField(text: $model.name) { Text(L.Family.inviteName) }
                    .focused($focused)
                    .textInputAutocapitalization(.words)
                    .submitLabel(.done)
                    .onSubmit { Task { await model.create() } }
                    .onChange(of: model.name) { _, new in
                        if new.count > InviteModel.maxLength { model.name = String(new.prefix(InviteModel.maxLength)) }
                    }
            } footer: {
                if let error = model.error {
                    Text(verbatim: error).foregroundStyle(Color.dangerText)
                } else {
                    Text(L.Family.inviteNameHint)
                }
            }
        }
        .pinnedBottomBar {
            PrimaryButton(title: L.Family.inviteCreate, busy: model.busy) { Task { await model.create() } }
                .padding(.horizontal, 24)
                .padding(.bottom, 8)
        }
        .onAppear { focused = FamilyDebug.screen == nil }
    }

    private func linkStep(_ link: CreatedLink) -> some View {
        ScrollView {
            VStack(spacing: 20) {
                Text(L.Family.inviteReady(model.madeFor))
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                TimelineView(.periodic(from: .now, by: 10)) { context in
                    OneTimeLinkView(url: link.url, expiresAt: link.expiresAt, now: context.date,
                                    shareText: String(localized: L.Family.inviteShareText(hub.me?.account.name ?? "")),
                                    footnote: String(localized: L.Family.inviteFootnote(AppFormat.dateTime(link.expiresAt))),
                                    qrLabel: L.Family.inviteQR, showsCountdown: false)
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
        }
        .pinnedBottomBar {
            PrimaryButton(title: L.Family.done) { dismiss() }
                .padding(.horizontal, 24)
                .padding(.bottom, 8)
        }
    }
}
