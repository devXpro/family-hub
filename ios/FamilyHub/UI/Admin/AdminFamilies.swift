import HubKit
import SwiftUI

// A2 (create a family), A3 (a family, with owner recovery through the Family tab's `RecoverySheet`) and A4 (erase a
// kept module's data).

// MARK: A2

struct CreateFamilySheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @State private var name = ""
    @State private var owner = ""
    @State private var nameError = false
    @State private var ownerError = false
    @State private var formError: (any Error)?
    @State private var busy = false
    @State private var created: AdminAccountCreated?
    @FocusState private var focus: Field?

    private enum Field { case name, owner }

    var body: some View {
        SheetFrame(title: Text(L.Admin.familyCreate), cancel: created == nil) {
            Group {
                if let created {
                    link(created)
                } else {
                    form
                }
            }
        }
        .onAppear { focus = .name }
        .errorAlert($formError)
        .debugOpen("create") {
            name = "Rivera"
            owner = "Dana"
            Task { await create() }
        }
    }

    private var form: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Admin.familyName).font(.footnote).foregroundStyle(Color.secondary)
                    TextField(text: $name, prompt: Text(L.Admin.familyNamePlaceholder)) { Text(L.Admin.familyName) }
                        .focused($focus, equals: .name)
                        .submitLabel(.next)
                        .onSubmit { focus = .owner }
                        .onChange(of: name) { _, new in
                            if new.count > 40 { name = String(new.prefix(40)) }
                            nameError = false
                        }
                    if nameError { Text(L.Admin.fieldRequired).font(.footnote).foregroundStyle(Color.dangerText) }
                }
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Admin.familyOwner).font(.footnote).foregroundStyle(Color.secondary)
                    TextField(text: $owner) { Text(L.Admin.familyOwner) }
                        .focused($focus, equals: .owner)
                        .submitLabel(.done)
                        .onSubmit { Task { await create() } }
                        .onChange(of: owner) { _, new in
                            if new.count > 40 { owner = String(new.prefix(40)) }
                            ownerError = false
                        }
                    if ownerError { Text(L.Admin.fieldRequired).font(.footnote).foregroundStyle(Color.dangerText) }
                }
            } footer: {
                Text(L.Admin.familyOwnerHint)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .pinnedBottomBar {
            BottomBar {
                PrimaryButton(title: L.Admin.familyCreateButton, busy: busy) { Task { await create() } }
            }
        }
    }

    private func link(_ created: AdminAccountCreated) -> some View {
        let family = quoted(created.account.name)
        return ScrollView {
            VStack(spacing: 16) {
                Text(L.Admin.familyCreated(family, owner.trimmingCharacters(in: .whitespaces)))
                    .font(.subheadline).foregroundStyle(Color.secondary).multilineTextAlignment(.center)
                TimelineView(.periodic(from: .now, by: 30)) { context in
                    OneTimeLinkView(url: created.invite.url, expiresAt: created.invite.expiresAt, now: context.date,
                                    shareText: String(localized: L.Admin.familyShareText(family)),
                                    footnote: String(localized: L.Admin.inviteFootnote(AppFormat.dateTime(created.invite.expiresAt))),
                                    qrLabel: L.Admin.inviteQR, showsCountdown: false)
                }
            }
            .padding(20)
        }
        .pinnedBottomBar {
            BottomBar { PrimaryButton(title: L.Admin.done) { dismiss() } }
        }
        .interactiveDismissDisabled()
    }

    private func create() async {
        let n = name.trimmingCharacters(in: .whitespaces), o = owner.trimmingCharacters(in: .whitespaces)
        nameError = n.isEmpty
        ownerError = o.isEmpty
        guard !nameError, !ownerError, !busy else { return }
        busy = true
        defer { busy = false }
        do {
            created = try await store.createFamily(name: n, owner: o)
        } catch is CancellationError {
        } catch {
            formError = error
        }
    }
}

// MARK: A3

struct FamilySheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(ActiveHub.self) private var hub
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    /// The family as the sheet was opened on it.
    let opened: AdminAccount
    @State private var typed = ""
    @State private var busy = false
    @State private var error: (any Error)?
    /// The owner's recovery in its own sheet.
    @State private var recovery: Recovery?
    @State private var revoking: AdminOwner?

    /// The family as it is now.
    private var account: AdminAccount { store.accounts?.first { $0.id == opened.id } ?? opened }

    private struct Recovery: Identifiable {
        let id: String
        let model: RecoveryModel
    }

    /// The recovery's link was just made.
    private var linkMade: Bool { if case .link = recovery?.model.phase { true } else { false } }

    var body: some View {
        SheetFrame(title: Text(verbatim: account.name), done: true) { content(account) }
        .errorAlert($error)
        .debugOpen("recovery") { if let owner = account.owners?.first { recover(owner) } }
        .sheet(item: $recovery) { RecoverySheet(model: $0.model) { Task { await store.refresh() } } }
        // The row behind the sheet says it before the sheet closes.
        .onChange(of: linkMade) { _, made in if made { Task { await store.refresh() } } }
        .confirmationDialog(revoking.map { String(localized: L.Admin.recoveryRevokeConfirm($0.name)) } ?? "",
                            isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } }),
                            titleVisibility: .visible, presenting: revoking) { owner in
            Button(role: .destructive) { Task { await revoke(owner) } } label: { Text(L.Admin.recoveryRevoke) }
        }
    }

    private func recover(_ owner: AdminOwner) {
        recovery = Recovery(id: owner.id, model: RecoveryModel(hub: hub, person: PersonRef(id: owner.id, name: owner.name),
                                                              route: .hub, live: owner.recovery.link))
    }

    private func content(_ account: AdminAccount) -> some View {
        List {
            Section {
                LabeledContent { Text(verbatim: account.members.formatted()).monospacedDigit() } label: { Text(L.Admin.familyPeopleTitle) }
                LabeledContent { Text(verbatim: account.modules.formatted()).monospacedDigit() } label: { Text(L.Admin.familyServicesTitle) }
                LabeledContent { Text(verbatim: AppFormat.day(account.createdAt)) } label: { Text(L.Admin.familyCreatedAt) }
            } footer: {
                Text(L.Admin.familyPrivate)
            }
            if hub.document?.gatekeeper.recovery == true, let owners = account.owners, !owners.isEmpty {
                ownersSection(owners)
            }
            if hub.me?.account.id == account.id {
                Section { Text(L.Admin.familyOwn).font(.footnote).foregroundStyle(Color.secondary) }
                    .listRowBackground(Color.clear)
            } else {
                deleteSection(account)
            }
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private func ownersSection(_ owners: [AdminOwner]) -> some View {
        Section {
            ForEach(owners) { owner in
                HStack(spacing: 8) {
                    Button { recover(owner) } label: {
                        AdaptiveHStack(spacing: 12) {
                            AvatarView(id: owner.id, name: owner.name)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: owner.name).foregroundStyle(Color.primary)
                                Text(owner.recovery.link.map { L.Admin.recoveryUntil(AppFormat.relativeLong($0.expiresAt)) } ?? L.Admin.recoveryOwner)
                                    .font(.subheadline).foregroundStyle(Color.secondary)
                            }
                            // The separator starts at the name (58), not under the circle (P6).
                            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
                            Spacer(minLength: 0)
                        }
                    }
                    .accessibilityLabel(Text(L.Admin.recoveryOpenLabel(owner.name)))
                    if owner.recovery.link != nil {
                        Button { revoking = owner } label: { Text(L.Admin.recoveryRevokeShort) }
                            .buttonStyle(.glass)
                            .tint(.red)
                            .controlSize(.small)
                    }
                }
            }
        } header: {
            Text(L.Admin.familyOwners)
        } footer: {
            Text(L.Admin.recoveryOwnerFooter)
        }
    }

    private func deleteSection(_ account: AdminAccount) -> some View {
        Section {
            VStack(alignment: .leading, spacing: 6) {
                Text(L.Admin.familyDeleteType(account.name)).font(.footnote).foregroundStyle(Color.secondary)
                TextField(text: $typed, prompt: Text(verbatim: account.name)) { Text(L.Admin.familyName) }
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
            }
            DestructiveFilledButton(title: L.Admin.familyDelete, busy: busy,
                                    disabled: typed.trimmingCharacters(in: .whitespaces) != account.name) {
                Task { await delete(account) }
            }
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
        }
    }

    private func delete(_ account: AdminAccount) async {
        busy = true
        defer { busy = false }
        do {
            try await store.deleteFamily(account, typed: typed.trimmingCharacters(in: .whitespaces)) { dismiss() }
            app.showToast(L.Admin.familyDeleted(quoted(account.name)), haptic: .warning)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    private func revoke(_ owner: AdminOwner) async {
        do {
            try await store.withdrawRecovery(for: owner)
            app.showToast(L.Admin.recoveryRevoked, haptic: .warning)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

// MARK: A4

struct KeptSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    @Environment(AppModel.self) private var app
    let moduleID: String
    @State private var typed = ""
    @State private var busy = false
    @State private var error: (any Error)?
    @State private var job: JobModel?

    var body: some View {
        let name = quoted(moduleID)
        SheetFrame(title: Text(L.Admin.keptWipeTitle(name)), cancel: job == nil) {
            if let job {
                JobProgressView(model: job, kind: .wipe, moduleName: name)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button { dismiss() } label: { Image(systemName: "xmark") }.accessibilityLabel(Text(L.close))
                        }
                    }
                    .pinnedBottomBar {
                        if job.outcome == .succeeded { BottomBar { PrimaryButton(title: L.Admin.done) { dismiss() } } }
                    }
                    .id(job.id)
            } else {
                form(name)
            }
        }
        .errorAlert($error)
        .debugOpen("wipe") {
            typed = moduleID
            Task { await wipe() }
        }
    }

    private func form(_ name: String) -> some View {
        List {
            Section {
                Text(L.Admin.keptWipeText(name)).font(.subheadline)
            }
            .listRowBackground(Color.clear)
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Admin.keptWipeType(moduleID)).font(.footnote).foregroundStyle(Color.secondary)
                    TextField(text: $typed, prompt: Text(verbatim: moduleID)) { Text(verbatim: moduleID) }
                        .font(.body.monospaced())
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                }
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .pinnedBottomBar {
            BottomBar {
                DestructiveFilledButton(title: L.Admin.keptWipeButton, busy: busy,
                                        disabled: typed.trimmingCharacters(in: .whitespaces) != moduleID) {
                    Task { await wipe() }
                }
                Button {
                    dismiss()
                    nav.path.append(.deploy(DeployStart(module: moduleID)))
                } label: {
                    Text(L.Admin.keptInstall).frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
            }
        }
    }

    private func wipe() async {
        busy = true
        defer { busy = false }
        do {
            if let started = try await store.wipeKept(moduleID, typed: typed.trimmingCharacters(in: .whitespaces)) {
                let model = JobModel(started)
                model.onEnd = { ended in
                    await store.jobEnded(on: moduleID)
                    if ended.state == .succeeded { app.showToast(L.Admin.keptWiped(quoted(moduleID)), haptic: .warning) }
                }
                job = model
            } else {
                // Nothing was kept any more: the families are free at once.
                dismiss()
                await store.jobEnded(on: moduleID)
                app.showToast(L.Admin.keptWiped(quoted(moduleID)), haptic: .warning)
            }
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
