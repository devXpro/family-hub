import HubKit
import SwiftUI

/// F3: a person of the family (a sheet), for an owner: who they are, «Восстановить доступ» (only where the hub
/// restores access) with the live link and its «Отозвать», and «Удалить из семьи». The web has no sheet without a
/// permission catalog; the app has one so that recovery has a home.
struct PersonSheet: View {
    let hub: ActiveHub
    let family: FamilyModel
    let member: Member
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var appModel
    @State private var path: [Step] = FamilyDebug.has("recovery") || FamilyDebug.has("recovery-link") || FamilyDebug.has("recovery-live") ? [.recovery] : []
    @State private var confirmsRemoval = false
    @State private var busy = false
    @State private var error: (any Error)?

    private enum Step: Hashable { case recovery }

    /// The member as the list holds it now (a live link may have changed under the sheet).
    private var current: Member {
        family.account?.members.first { $0.id == member.id } ?? member
    }

    var body: some View {
        NavigationStack(path: $path) {
            List {
                Section {
                    VStack(spacing: 8) {
                        AvatarView(id: member.id, name: member.name, size: 64,
                                   colorIndex: family.account?.peopleColors?[member.id])
                        Text(verbatim: member.name).font(.title2.bold()).nameText()
                        Text(verbatim: AppFormat.join([
                            String(localized: member.role == .owner ? L.roleOwner : L.roleMember),
                            String(localized: L.Family.memberSince(AppFormat.day(member.joinedAt))),
                        ]))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity)
                    .listRowBackground(Color.clear)
                    .accessibilityElement(children: .combine)
                }
                if family.canRecover(member) {
                    Section {
                        if let link = current.recovery.link, link.expiresAt > .now {
                            liveLinkRow(link)
                        }
                        NavigationLink(value: Step.recovery) {
                            AdaptiveHStack(spacing: 12) {
                                IconTile(symbol: "key.fill", color: Color(tile: .orange))
                                Text(L.Family.recoveryTitle).foregroundStyle(.tint)
                            }
                        }
                    } footer: {
                        Text(L.Family.recoveryRowFooter(member.name))
                    }
                }
                Section {
                    Button(role: .destructive) { confirmsRemoval = true } label: {
                        HStack {
                            Spacer()
                            if busy { ProgressView() } else { Text(L.Family.memberRemove) }
                            Spacer()
                        }
                    }
                    .disabled(busy)
                }
            }
            .navigationTitle(Text(verbatim: member.name))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.close) }
                }
            }
            .navigationDestination(for: Step.self) { _ in
                RecoveryView(model: RecoveryModel(hub: hub, person: PersonRef(id: member.id, name: member.name),
                                                  live: current.recovery.link),
                             onFinish: { Task { await family.load() }; dismiss() })
            }
            .confirmationDialog(Text(L.Family.memberRemoveConfirm(member.name)), isPresented: $confirmsRemoval,
                                titleVisibility: .visible) {
                Button(role: .destructive) { Task { await remove() } } label: { Text(L.Family.memberRemove) }
            } message: {
                Text(L.Family.memberRemoveText(member.name))
            }
            .errorAlert($error)
        }
        .presentationDetents([.large])
    }

    private func liveLinkRow(_ link: RecoveryLinkInfo) -> some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(L.Family.recoveryLink)
                Text(L.Family.recoveryLiveRow(AppFormat.relative(link.expiresAt), link.createdBy.name))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            Button { Task { await revokeLink() } } label: {
                Text(L.Family.inviteRevoke)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Color.dangerText)
                    .padding(.horizontal, 12)
                    .frame(minHeight: 32)
                    .background(Color(.tertiarySystemFill), in: .capsule)
            }
            .buttonStyle(.plain)
            .disabled(busy)
            .accessibilityLabel(Text(L.Family.recoveryRevokeLabel(member.name)))
        }
    }

    private func revokeLink() async {
        busy = true
        defer { busy = false }
        do {
            do {
                try await hub.call { try await $0.deleteMemberRecovery(personID: member.id) }
            } catch let error as HubError where error.code == .notFound {
                // gone already: the list is read again either way
            }
            appModel.showToast(L.Family.recoveryRevoked, haptic: .warning)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
        await family.load()
    }

    private func remove() async {
        busy = true
        defer { busy = false }
        do {
            try await hub.call(stepUp: L.Family.stepUpRemoveMember(member.name)) { try await $0.removeMember(id: member.id) }
            dismiss()
            appModel.showToast(L.Family.memberRemoved(member.name), haptic: .warning)
            await family.load()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            dismiss()
            await family.load()
        } catch {
            self.error = error
        }
    }
}
