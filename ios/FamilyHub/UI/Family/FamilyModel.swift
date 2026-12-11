import Foundation
import HubKit
import Observation

/// What F1 shows and does: the family's people and invites, and the counts behind «Ключи входа» and «Где выполнен
/// вход». Every read goes through the active hub's call helper.
@Observable
@MainActor
final class FamilyModel {
    let hub: ActiveHub
    private(set) var account: Account?
    /// The people read failed and there is nothing to show yet.
    private(set) var accountError: (any Error)?
    private(set) var passkeyCount: Int?
    private(set) var sessionCount: Int?
    private(set) var isLoading = false

    /// Starts from the hub's snapshot: the people and the counts, drawn at once and read again by `load`.
    init(hub: ActiveHub) {
        self.hub = hub
        account = hub.snapshot?.account
        passkeyCount = hub.snapshot?.passkeys?.count
        sessionCount = hub.snapshot?.sessions?.count
    }

    /// The family's name: the account's, else the person's, else the saved hub's.
    var title: String { account?.name ?? hub.me?.account.name ?? hub.saved.name }

    /// The hub's discovery says the hub restores access (IA §1.5).
    var recoveryOn: Bool { hub.document?.gatekeeper.recovery ?? false }

    /// Reads everything F1 shows: the person (the pending-recovery banner), the people, the two counts. A failed
    /// counts read leaves the old value; a failed people read shows its error only while there is nothing yet.
    func load() async {
        isLoading = true
        defer { isLoading = false }
        async let me: Void = hub.refreshMe()
        async let account: Void = loadAccount()
        async let counts: Void = loadCounts()
        _ = await (me, account, counts)
    }

    private func loadAccount() async {
        do {
            let fresh = try await hub.call { try await $0.account() }
            if fresh != account { account = fresh }
            accountError = nil
            hub.keep { $0.setAccount(fresh) }
        } catch is CancellationError {
        } catch {
            if account == nil { accountError = error }
        }
    }

    private func loadCounts() async {
        if let passkeys = try? await hub.call({ try await $0.passkeys() }) {
            if passkeys.count != passkeyCount { passkeyCount = passkeys.count }
            hub.keep { $0.passkeys = passkeys }
        }
        if let sessions = try? await hub.call({ try await $0.sessions() }) {
            if sessions.count != sessionCount { sessionCount = sessions.count }
            hub.keep { $0.sessions = sessions }
        }
    }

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
        account?.invites.removeAll { $0.id == invite.id }
        await loadAccount()
    }
}
