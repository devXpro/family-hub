import HubKit
import SwiftUI

// A2 (create a family), A3 (a family, with owner recovery), F4's admin scope (restore an owner's access) and A4 (erase
// a kept module's data).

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
                    if nameError { Text(L.Admin.fieldRequired).font(.footnote).foregroundStyle(.red) }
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
                    if ownerError { Text(L.Admin.fieldRequired).font(.footnote).foregroundStyle(.red) }
                }
            } footer: {
                Text(L.Admin.familyOwnerHint)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .bottom) {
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
                LinkCard(url: created.invite.url, expiresAt: created.invite.expiresAt,
                         shareText: String(localized: L.Admin.familyShareText(family)),
                         qrLabel: L.Admin.inviteQR, linkLabel: L.Admin.inviteLink,
                         footnote: L.Admin.inviteFootnote(Words.dateTime(created.invite.expiresAt)), countsDown: false)
            }
            .padding(20)
        }
        .safeAreaInset(edge: .bottom) {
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
    let accountID: String
    @State private var typed = ""
    @State private var busy = false
    @State private var error: (any Error)?
    @State private var recovering: AdminOwner?
    @State private var revoking: AdminOwner?

    private var account: AdminAccount? { store.accounts?.first { $0.id == accountID } }

    var body: some View {
        SheetFrame(title: Text(verbatim: account?.name ?? ""), done: true) {
            if let account {
                content(account)
            } else {
                Color.clear
            }
        }
        .errorAlert($error)
        .debugOpen("recovery") { recovering = account?.owners?.first }
        .debugOpen("recovery-link") { recovering = account?.owners?.first }
        .sheet(item: $recovering) { owner in
            RecoverySheet(owner: owner)
        }
        .confirmationDialog(revoking.map { String(localized: L.Admin.recoveryRevokeConfirm($0.name)) } ?? "",
                            isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } }),
                            titleVisibility: .visible, presenting: revoking) { owner in
            Button(role: .destructive) { Task { await revoke(owner) } } label: { Text(L.Admin.recoveryRevoke) }
        }
    }

    private func content(_ account: AdminAccount) -> some View {
        List {
            Section {
                LabeledContent { Text(verbatim: account.members.formatted()).monospacedDigit() } label: { Text(L.Admin.familyPeopleTitle) }
                LabeledContent { Text(verbatim: account.modules.formatted()).monospacedDigit() } label: { Text(L.Admin.familyServicesTitle) }
                LabeledContent { Text(verbatim: Words.date(account.createdAt)) } label: { Text(L.Admin.familyCreatedAt) }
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
                    Button { recovering = owner } label: {
                        HStack(spacing: 12) {
                            InitialsTile(id: owner.id, name: owner.name)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: owner.name).foregroundStyle(Color.primary)
                                Text(owner.recovery.map { L.Admin.recoveryUntil(Words.relative($0.expiresAt)) } ?? L.Admin.recoveryOwner)
                                    .font(.subheadline).foregroundStyle(Color.secondary)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                    .accessibilityLabel(Text(L.Admin.recoveryOpenLabel(owner.name)))
                    if owner.recovery != nil {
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
            try await store.deleteFamily(account, typed: typed.trimmingCharacters(in: .whitespaces))
            app.showToast(L.Admin.familyDeleted(quoted(account.name)))
            dismiss()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    private func revoke(_ owner: AdminOwner) async {
        do {
            try await store.withdrawRecovery(for: owner)
            app.showToast(L.Admin.recoveryRevoked)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

// MARK: F4, admin scope

/// «Восстановить доступ» for an owner: what happens first, then the link (step-up), shown once with the time left.
struct RecoverySheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    let owner: AdminOwner
    @State private var created: CreatedRecoveryLink?
    @State private var busy = false
    @State private var error: (any Error)?
    @State private var confirmingRevoke = false

    /// The owner as the list has them now: a link made or withdrawn changes the row.
    private var live: RecoveryLinkInfo? {
        store.accounts?.lazy.compactMap { $0.owners?.first { $0.id == owner.id } }.first?.recovery
    }

    var body: some View {
        SheetFrame(title: Text(L.Admin.recoveryTitle), cancel: created == nil) {
            Group {
                if let created { link(created) } else { explain }
            }
        }
        .errorAlert($error)
        .debugOpen("recovery-link") { Task { await create() } }
        .confirmationDialog(Text(L.Admin.recoveryRevokeConfirm(owner.name)), isPresented: $confirmingRevoke,
                            titleVisibility: .visible) {
            Button(role: .destructive) { Task { await revoke() } } label: { Text(L.Admin.recoveryRevoke) }
        }
    }

    private var explain: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text(L.Admin.recoveryText(owner.name)).font(.callout)
                RecoveryConsequences(name: owner.name)
                if let live {
                    Text(L.Admin.recoveryLive(Words.relative(live.expiresAt), live.createdBy.name))
                        .font(.footnote).foregroundStyle(Color.secondary)
                }
                if let refused { Text(verbatim: refused).font(.footnote).foregroundStyle(.red) }
            }
            .padding(20)
        }
        .safeAreaInset(edge: .bottom) {
            BottomBar {
                PrimaryButton(title: live == nil ? L.Admin.recoveryCreate : L.Admin.recoveryReplace, busy: busy) {
                    Task { await create() }
                }
                if live != nil {
                    Button(role: .destructive) { confirmingRevoke = true } label: {
                        Text(L.Admin.recoveryRevoke).frame(maxWidth: .infinity, minHeight: 30)
                    }
                    .buttonStyle(.glass)
                    .controlSize(.large)
                    .disabled(busy)
                }
            }
        }
    }

    /// `403 recovery_refused` stays under the button: no retry.
    @State private var refused: String?

    private func link(_ created: CreatedRecoveryLink) -> some View {
        ScrollView {
            VStack(spacing: 16) {
                Text(L.Admin.recoveryReady(owner.name)).font(.subheadline).foregroundStyle(Color.secondary)
                    .multilineTextAlignment(.center)
                LinkCard(url: created.url, expiresAt: created.expiresAt,
                         shareText: String(localized: L.Admin.recoveryShareText(owner.name)),
                         qrLabel: L.Admin.recoveryQR, linkLabel: L.Admin.recoveryLink,
                         footnote: L.Admin.recoveryFootnote(owner.name))
            }
            .padding(20)
        }
        .safeAreaInset(edge: .bottom) {
            BottomBar {
                PrimaryButton(title: L.Admin.done) { dismiss() }
                Button(role: .destructive) { confirmingRevoke = true } label: {
                    Text(L.Admin.recoveryRevoke).frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.glass)
                .controlSize(.large)
                .disabled(busy)
            }
        }
        .interactiveDismissDisabled()
    }

    private func create() async {
        busy = true
        refused = nil
        defer { busy = false }
        do {
            created = try await store.issueRecovery(for: owner)
        } catch is CancellationError {
        } catch let error as HubError where error.code == .recoveryRefused {
            refused = ErrorWords.text(for: error)
        } catch let error as HubError where error.code == .notFound {
            // The owner is gone: the list is read again and the sheet closes.
            await store.refreshAccounts()
            dismiss()
        } catch {
            self.error = error
        }
    }

    private func revoke() async {
        busy = true
        defer { busy = false }
        do {
            try await store.withdrawRecovery(for: owner)
            app.showToast(L.Admin.recoveryRevoked)
            dismiss()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

/// The consequences of a recovery link, spelled out before it is made.
struct RecoveryConsequences: View {
    let name: String

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            item("key.fill", .red, L.Admin.recoveryWipe(name))
            item("checkmark.circle.fill", .green, L.Admin.recoveryKeep)
            item("clock.fill", .secondary, L.Admin.recoveryOnce)
            item("clock.arrow.circlepath", .secondary, L.Admin.recoveryLog(name))
            item("hand.raised.fill", .orange, L.Admin.recoveryHand(name))
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Text(L.Admin.recoveryConsequences))
    }

    private func item(_ symbol: String, _ color: Color, _ words: LocalizedStringResource) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Image(systemName: symbol).foregroundStyle(color).frame(width: 22).accessibilityHidden(true)
            Text(words).font(.subheadline)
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
    @State private var job: Job?
    @State private var model: JobModel?
    @State private var succeeded = false

    var body: some View {
        let name = quoted(moduleID)
        SheetFrame(title: Text(L.Admin.keptWipeTitle(name)), cancel: job == nil) {
            if let job, let model {
                JobProgressView(model: model, kind: .wipe, moduleName: name)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button { dismiss() } label: { Image(systemName: "xmark") }.accessibilityLabel(Text(L.close))
                        }
                    }
                    .safeAreaInset(edge: .bottom) {
                        if succeeded { BottomBar { PrimaryButton(title: L.Admin.done) { dismiss() } } }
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
        .safeAreaInset(edge: .bottom) {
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
                    await store.jobEnded()
                    if ended.state == .succeeded {
                        succeeded = true
                        app.showToast(L.Admin.keptWiped(quoted(moduleID)))
                    }
                }
                self.model = model
                job = started
            } else {
                // Nothing was kept any more: the families are free at once.
                await store.jobEnded()
                app.showToast(L.Admin.keptWiped(quoted(moduleID)))
                dismiss()
            }
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
