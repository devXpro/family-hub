import Foundation
import HubKit
import Observation

/// What F1 shows and does: the family's people and invites, and the counts behind «Ключи входа» and «Где выполнен
/// вход». Everything it draws is `Screen.family` (`hub.data`).
@Observable
@MainActor
final class FamilyModel {
    let hub: ActiveHub

    init(hub: ActiveHub) { self.hub = hub }

    private var data: HubData { hub.data }

    var account: Account? { data[.account] }
    /// The people could not be read and there is nothing to show of them yet.
    var accountError: (any Error)? { data.failure(.account) }
    var passkeyCount: Int? { data[.passkeys]?.count }
    var sessionCount: Int? { data[.sessions]?.count }
    /// What the «Интернет семьи» row says; nil: no row (only the owner has one, and only on a hub with tunnels).
    var tunnel: TunnelPhase? { hub.isOwner ? data[.tunnelPhase(.family)] : nil }

    /// The family's name: the account's, else the person's, else the saved hub's.
    var title: String { account?.name ?? hub.me?.account.name ?? hub.saved.name }

    /// The hub's discovery says the hub restores access (IA §1.5).
    var recoveryOn: Bool { hub.document?.gatekeeper.recovery ?? false }

    /// Reads everything F1 shows again, in one change.
    func load() async { await data.refresh(.family, maxAge: .zero) }

    // MARK: Who may be tapped

    /// The owner may open another person's sheet; a member sees the list only. Another owner is for the superadmin
    /// alone when the hub has co-owners; Family Hub has none, so every other person is open to an owner.
    func canManage(_ member: Member) -> Bool {
        hub.isOwner && !member.you
    }

    /// «Восстановить доступ» is offered for this person: the hub restores access (discovery) and the row says the
    /// viewer may recover them (the hub sends `recovery` only then; absent is "not allowed").
    func canRecover(_ member: Member) -> Bool {
        recoveryOn && member.recovery.isAllowed
    }

    // MARK: Invites

    /// Revokes an open invite (an owner's step-up if the hub asks), then reads the people again.
    func revokeInvite(_ invite: InviteRow) async throws {
        try await hub.call(stepUp: L.Family.stepUpInviteRevoke) { try await $0.deleteInvite(id: invite.id) }
        data.change(.account) { $0.invites.removeAll { $0.id == invite.id } }
        await load()
    }
}
