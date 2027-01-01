import HubKit
import Observation
import SwiftUI

/// F4's logic: «Восстановить доступ» for one person (gatekeeper `RecoverySheet`): the consequences first, then the
/// link (shown once), then «Отозвать». Two routes: the family's own (an owner, for a person of the family) and the
/// hub's (the superadmin, for an owner of any family). Both take an empty body; issuing needs a step-up.
@Observable
@MainActor
final class RecoveryModel {
    /// Whose route: `family` is `/api/account/members/{id}/recovery`, `hub` is `/api/admin/owners/{id}/recovery`.
    enum Route: Sendable { case family, hub }

    enum Phase {
        case explain
        /// The link is made and on screen; its URL is never read again.
        case link(CreatedRecoveryLink)
    }

    let hub: ActiveHub
    let person: PersonRef
    let route: Route
    /// The person's live link, if any: a new one replaces it.
    private(set) var live: RecoveryLinkInfo?
    private(set) var phase = Phase.explain
    private(set) var busy = false
    /// Under the button: `recovery_refused` and any other refusal. A refusal is never retried.
    private(set) var error: HubError?
    /// The person is gone (`404`), or the link was revoked: the sheet closes and the list is read again.
    private(set) var finished = false
    /// What the sheet last did, for the capsule once it closes.
    private(set) var outcome: Outcome?

    enum Outcome: Equatable { case revoked, gone }

    init(hub: ActiveHub, person: PersonRef, route: Route = .family, live: RecoveryLinkInfo? = nil) {
        self.hub = hub
        self.person = person
        self.route = route
        self.live = live
    }

    /// The error that no retry fixes: the chain does not allow it.
    var refused: Bool { error?.code == .recoveryRefused }

    /// Makes the link (a new one replaces any older one).
    func create() async {
        busy = true
        error = nil
        defer { busy = false }
        do {
            let link = try await hub.call(stepUp: L.Family.stepUpRecovery(person.name)) { [route, person] api in
                switch route {
                case .family: try await api.createMemberRecovery(personID: person.id)
                case .hub: try await api.createOwnerRecovery(personID: person.id)
                }
            }
            phase = .link(link)
            // Under the sheet: the person's row says so when the sheet goes.
            Task { [hub, route] in await hub.data.refresh(route == .family ? .family : .admin, maxAge: .zero) }
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            outcome = .gone
            self.error = error
            finished = true
        } catch let error as HubError {
            self.error = error
        } catch {
            self.error = HubError(code: .other("unknown"))
        }
    }

    /// Withdraws the live link. `404` counts as done (used, expired or gone meanwhile), as on the web.
    func revoke() async {
        busy = true
        error = nil
        defer { busy = false }
        do {
            try await hub.call { [route, person] api in
                switch route {
                case .family: try await api.deleteMemberRecovery(personID: person.id)
                case .hub: try await api.deleteOwnerRecovery(personID: person.id)
                }
            }
            live = nil
            outcome = .revoked
            finished = true
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            live = nil
            outcome = .revoked
            finished = true
        } catch let error as HubError {
            self.error = error
        } catch {
            self.error = HubError(code: .other("unknown"))
        }
    }
}

/// F4: what a recovery link does, the button that makes it, then the link. Used pushed (from F3) and as a sheet
/// (`RecoverySheet`, for the hub's families). **Never** offers «Открыть в приложении»: the link is for another person.
struct RecoveryView: View {
    @State var model: RecoveryModel
    /// Closes the whole presentation (the sheet around it); the list is read again by whoever opened it.
    let onFinish: () -> Void
    @Environment(AppModel.self) private var appModel

    var body: some View {
        Group {
            switch model.phase {
            case .explain: explain
            case .link(let link): linkStep(link)
            }
        }
        .navigationTitle(Text(L.Family.recoveryTitle))
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: model.finished) { _, finished in
            guard finished else { return }
            if model.outcome == .revoked { appModel.showToast(L.Family.recoveryRevoked, haptic: .warning) }
            onFinish()
        }
        .task {
            if FamilyDebug.has("recovery-link"), case .explain = model.phase { await model.create() }
        }
    }

    // MARK: Explain

    private var explain: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text(L.Family.recoveryText(model.person.name))
                    .font(.callout)
                consequences
                if let live = model.live {
                    Text(L.Family.recoveryLive(AppFormat.relative(live.expiresAt), live.createdBy.name))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                if let error = model.error {
                    Text(verbatim: ErrorWords.text(for: error))
                        .font(.footnote)
                        .foregroundStyle(Color.dangerText)
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
        }
        .pinnedBottomBar {
            VStack(spacing: 10) {
                PrimaryButton(title: model.live == nil ? L.Family.recoveryCreate : L.Family.recoveryReplace,
                              busy: model.busy) { Task { await model.create() } }
                    .disabled(model.refused)
                if model.live != nil {
                    Button(role: .destructive) { Task { await model.revoke() } } label: {
                        Text(L.Family.recoveryRevoke).frame(maxWidth: .infinity, minHeight: 30)
                    }
                    .buttonStyle(.glass)
                    .controlSize(.large)
                    .disabled(model.busy)
                }
            }
            .padding(.horizontal, 24)
            .padding(.bottom, 8)
        }
    }

    /// The consequences, spelled out (the web's `RecoveryConsequences`, issuer side).
    private var consequences: some View {
        let name = model.person.name
        let items: [(String, Color, LocalizedStringResource)] = [
            ("key.fill", .red, L.recoveryWipe(name)),
            ("checkmark.circle.fill", .green, L.recoveryKeep),
            ("clock.fill", .secondary, L.Family.recoveryOnce),
            ("clock.arrow.circlepath", .secondary, L.recoveryLog(name)),
            ("hand.raised.fill", .orange, L.Family.recoveryHand(name)),
        ]
        return VStack(alignment: .leading, spacing: 12) {
            ForEach(items.indices, id: \.self) { index in
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: items[index].0)
                        .foregroundStyle(items[index].1)
                        .frame(width: 22)
                        .accessibilityHidden(true)
                    Text(items[index].2)
                        .font(.subheadline)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .padding(16)
        .background(Color(.secondarySystemFill), in: .rect(cornerRadius: 16, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Text(L.recoveryConsequences))
    }

    // MARK: The link

    private func linkStep(_ link: CreatedRecoveryLink) -> some View {
        ScrollView {
            VStack(spacing: 20) {
                Text(L.Family.recoveryReady(model.person.name))
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                TimelineView(.periodic(from: .now, by: 10)) { context in
                    OneTimeLinkView(url: link.url, expiresAt: link.expiresAt, now: context.date,
                                    shareText: String(localized: L.Family.recoveryShareText(model.person.name)),
                                    footnote: String(localized: L.Family.recoveryFootnote(model.person.name)),
                                    qrLabel: L.Family.recoveryQR)
                }
                if let error = model.error {
                    Text(verbatim: ErrorWords.text(for: error))
                        .font(.footnote)
                        .foregroundStyle(Color.dangerText)
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
        }
        .pinnedBottomBar {
            VStack(spacing: 10) {
                Button(role: .destructive) {
                    Task { await model.revoke() }
                } label: {
                    Text(L.Family.recoveryRevoke).frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.glass)
                .controlSize(.large)
                .disabled(model.busy)
                PrimaryButton(title: L.Family.done, action: onFinish)
            }
            .padding(.horizontal, 24)
            .padding(.bottom, 8)
        }
    }
}

/// F4 as a sheet of its own: for the hub's families (A3 of the Управление tab) and anywhere a person's sheet does not
/// already hold it.
struct RecoverySheet: View {
    let model: RecoveryModel
    let onFinish: () -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            RecoveryView(model: model, onFinish: { onFinish(); dismiss() })
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button { dismiss() } label: { Text(L.close) }
                    }
                }
        }
    }
}
