import HubKit
import SwiftUI

/// The Семья tab's root (F1): the person, the hub, the family's people, sign-in, language and appearance, the log,
/// «Выйти» and «Удалить всё».
struct FamilyTab: View {
    @Environment(ActiveHub.self) private var hub

    var body: some View {
        FamilyRoot(hub: hub)
    }
}

/// The pages Семья pushes.
enum FamilyRoute: Hashable {
    /// S1 «Хаб» (A1).
    case hub
    /// F5 «Ключи входа».
    case passkeys
    /// F8 «Где выполнен вход».
    case sessions
    /// F10 «Оформление».
    case appearance
    /// F11 «Журнал семьи» / «Мой журнал».
    case audit
    /// F12 «Удалить всё».
    case delete
}

struct FamilyRoot: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var appModel
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @State private var family: FamilyModel
    @State private var path: [FamilyRoute]
    @State private var inviting: Bool
    @State private var person: Member?
    @State private var revoking: InviteRow?
    @State private var error: (any Error)?
    @State private var debugNotice: [NoticeConnection]?
    @AppStorage(AppearanceSetting.key) private var appearance = AppearanceSetting.system.rawValue

    init(hub: ActiveHub) {
        self.hub = hub
        _family = State(initialValue: FamilyModel(hub: hub))
        _path = State(initialValue: FamilyDebug.path)
        _inviting = State(initialValue: FamilyDebug.sheet == .invite)
    }

    var body: some View {
        NavigationStack(path: $path) {
            ScrollViewReader { proxy in
                List {
                    if let pending = hub.livePendingRecovery {
                        Section { PendingRecoveryBanner(pending: pending) }
                    }
                    Section {
                        if let me = hub.me {
                            PersonRow(me: me)
                        }
                        NavigationLink(value: FamilyRoute.hub) {
                            HubRow(name: hub.document?.name ?? hub.saved.name, origin: hub.origin)
                        }
                    }
                    peopleSection
                    Section {
                        NavigationLink(value: FamilyRoute.passkeys) {
                            TileRow(symbol: "key.fill", title: L.Family.passkeys, value: family.passkeyCount.map(String.init))
                        }
                        NavigationLink(value: FamilyRoute.sessions) {
                            TileRow(symbol: "iphone.and.arrow.forward", color: Color(tile: .blue), title: L.Family.sessions,
                                    value: family.sessionCount.map(String.init))
                        }
                    } header: {
                        Text(L.Family.security)
                    }
                    Section {
                        Button { openURL(URL(string: UIApplication.openSettingsURLString)!) } label: {
                            HStack {
                                TileRow(symbol: "globe", color: Color(tile: .indigo), title: L.Family.language,
                                        value: Self.languageName)
                                Image(systemName: "chevron.forward")
                                    .font(.footnote.weight(.semibold))
                                    .foregroundStyle(.tertiary)
                                    .accessibilityHidden(true)
                            }
                        }
                        .foregroundStyle(.primary)
                        NavigationLink(value: FamilyRoute.appearance) {
                            TileRow(symbol: "paintpalette.fill", color: Color(tile: .purple), title: L.Family.appearance,
                                    value: String(localized: AppearanceSetting(rawValue: appearance)?.title ?? L.Family.appearanceSystem))
                        }
                    } header: {
                        Text(L.Family.languageAndAppearance)
                    } footer: {
                        Text(L.Family.languageFooter)
                    }
                    Section {
                        NavigationLink(value: FamilyRoute.audit) {
                            TileRow(symbol: "clock.arrow.circlepath", color: Color(tile: .teal),
                                    title: hub.isOwner ? L.Family.auditFamilyTitle : L.Family.auditMineTitle)
                        }
                    }
                    Section {
                        SignOutRow()
                    }
                    .id(hub.isOwner ? "signout" : "bottom")
                    if hub.isOwner {
                        Section {
                            NavigationLink(value: FamilyRoute.delete) {
                                TileRow(symbol: "trash.fill", color: .red, title: L.Family.delete, titleColor: .red)
                            }
                        } footer: {
                            Text(L.Family.deleteFooter(family.title))
                        }
                        .id("bottom")
                    }
                }
                .task(id: family.account?.id) {
                    if FamilyDebug.has("f1-bottom"), family.account != nil {
                        try? await Task.sleep(for: .milliseconds(600))
                        proxy.scrollTo("bottom", anchor: .bottom)
                    }
                }
            }
            .navigationTitle(Text(verbatim: family.title))
            .refreshable { await family.load() }
            .confirmationDialog(Text(L.Family.inviteRevokeConfirm(revoking?.name ?? "")), isPresented: revokingShown,
                                titleVisibility: .visible, presenting: revoking) { invite in
                Button(role: .destructive) {
                    Task { await revoke(invite) }
                } label: {
                    Text(L.Family.inviteRevoke)
                }
            } message: { _ in
                Text(L.Family.inviteRevokeText)
            }
            .navigationDestination(for: FamilyRoute.self) { route in
                switch route {
                case .hub: HubSettingsView()
                case .passkeys: PasskeysView(hub: hub, appModel: appModel, onChange: { Task { await family.load() } })
                case .sessions: SessionsView(hub: hub, onChange: { Task { await family.load() } })
                case .appearance: AppearanceView()
                case .audit: AuditView(hub: hub, scope: .family)
                case .delete: DeleteView(hub: hub, family: family)
                }
            }
        }
        .task {
            await FamilyDebug.prepare(hub: hub)
            await family.load()
            await stageForDebug()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await family.load() } }
        }
        .sheet(isPresented: $inviting) {
            InviteSheet(hub: hub) { Task { await family.load() } }
                .closesOnLink($inviting)
        }
        .sheet(item: $person) { member in
            PersonSheet(hub: hub, family: family, member: member)
        }
        .errorAlert($error)
        #if DEBUG
        .sheet(isPresented: Binding(get: { debugNotice != nil }, set: { if !$0 { debugNotice = nil } })) {
            RecoveryNoticeSheet(title: String(localized: L.recoveryNoticeTitle),
                                message: String(localized: L.recoveryNoticeText("Alice", FamilyFormat.dateTime(.now))),
                                button: String(localized: L.recoveryNoticeOK), connections: debugNotice ?? [],
                                disconnectAll: {}, onClose: { debugNotice = nil })
                .presentationDetents([.large])
        }
        #endif
    }

    /// DEBUG launch arguments: the sheet or state a screenshot asks for.
    private func stageForDebug() async {
        #if DEBUG
        if FamilyDebug.opensPerson {
            person = family.account?.members.first { !$0.you }
        } else if FamilyDebug.has("notice") {
            debugNotice = await hub.ownConnections()
        } else if FamilyDebug.has("farewell") {
            await appModel.accountDeleted()
        }
        #endif
    }

    // MARK: The people

    @ViewBuilder
    private var peopleSection: some View {
        Section {
            if let account = family.account {
                ForEach(account.members) { member in
                    memberRow(member)
                }
                ForEach(account.invites) { invite in
                    inviteRow(invite)
                }
                if hub.isOwner {
                    Button { inviting = true } label: {
                        HStack(spacing: 12) {
                            IconTile(symbol: "person.badge.plus", color: Color(tile: .blue))
                            Text(L.Family.invite)
                            Spacer(minLength: 0)
                        }
                        .contentShape(.rect)
                    }
                    .foregroundStyle(.tint)
                }
            } else if let error = family.accountError {
                CompactError(error: error) { Task { await family.load() } }
            } else {
                DelayedPlaceholderRows()
            }
        } header: {
            Text(L.Family.people)
        } footer: {
            if hub.isOwner, family.account != nil {
                Text(family.recoveryOn ? L.Family.peopleFooterRecovery : L.Family.peopleFooter)
            }
        }
    }

    @ViewBuilder
    private func memberRow(_ member: Member) -> some View {
        let content = HStack(spacing: 12) {
            AvatarView(id: member.id, name: member.name)
            VStack(alignment: .leading, spacing: 2) {
                (member.you ? Text(L.Family.memberYou(member.name)) : Text(verbatim: member.name))
                    .foregroundStyle(.primary)
                Text(verbatim: memberSubtitle(member))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if family.canManage(member) {
                Image(systemName: "chevron.forward")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
        }
        .contentShape(.rect)
        if family.canManage(member) {
            Button { person = member } label: { content }
                .foregroundStyle(.primary)
        } else {
            content
        }
    }

    private func memberSubtitle(_ member: Member) -> String {
        let role = String(localized: member.role == .owner ? L.roleOwner : L.roleMember)
        if hub.isOwner, let link = member.recovery.link, link.expiresAt > .now {
            return FamilyFormat.join([role, String(localized: L.Family.recoveryUntil(FamilyFormat.relative(link.expiresAt)))])
        }
        return FamilyFormat.join([role, String(localized: L.Family.memberSince(FamilyFormat.day(member.joinedAt)))])
    }

    @ViewBuilder
    private func inviteRow(_ invite: InviteRow) -> some View {
        let content = HStack(spacing: 12) {
            IconTile(symbol: "envelope.fill", color: Color(tile: .gray))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: invite.name).foregroundStyle(.primary)
                Text(verbatim: FamilyFormat.join([
                    String(localized: L.Family.inviteUntil(FamilyFormat.relative(invite.expiresAt))),
                ]))
                .font(.footnote)
                .foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if hub.isOwner {
                Image(systemName: "chevron.forward")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
        }
        .contentShape(.rect)
        if hub.isOwner {
            Button { revoking = invite } label: { content }
                .foregroundStyle(.primary)
        } else {
            content
        }
    }

    private var revokingShown: Binding<Bool> {
        Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } })
    }

    private func revoke(_ invite: InviteRow) async {
        do {
            try await family.revokeInvite(invite)
            appModel.showToast(L.Family.inviteRevoked)
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            await family.load()
        } catch {
            self.error = error
        }
    }

    /// The app's language in its own name («Русский»).
    static var languageName: String {
        let code = Bundle.main.preferredLocalizations.first ?? "en"
        let locale = Locale(identifier: code)
        return (locale.localizedString(forIdentifier: code) ?? code).uppercasingFirst(with: locale)
    }
}

private extension String {
    func uppercasingFirst(with locale: Locale) -> String {
        guard let first else { return self }
        return String(first).uppercased(with: locale) + dropFirst()
    }
}

/// The signed-in person: initials, name, role.
struct PersonRow: View {
    let me: Me

    var body: some View {
        HStack(spacing: 12) {
            AvatarView(id: me.person.id, name: me.person.name, size: 44)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: me.person.name).font(.headline)
                Text(role).font(.subheadline).foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var role: String {
        let role = String(localized: me.person.role == .owner ? L.roleOwner : L.roleMember)
        return me.person.superadmin ? "\(role) · \(String(localized: L.roleSuperadmin))" : role
    }
}

/// F1's «Выйти»: signs out of the active hub on this iPhone, then O7 for it.
struct SignOutRow: View {
    @Environment(ActiveHub.self) private var hub
    @State private var busy = false

    var body: some View {
        Button(role: .destructive) {
            busy = true
            Task {
                await hub.signOut()
                busy = false
            }
        } label: {
            HStack {
                Spacer()
                if busy { ProgressView() } else { Text(L.signOut) }
                Spacer()
            }
        }
        .disabled(busy)
    }
}
