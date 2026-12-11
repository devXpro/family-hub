import HubKit
import SwiftUI

extension PasskeysModel {
    /// The model with the app's own Face ID step and its Keychain.
    convenience init(hub: ActiveHub, appModel: AppModel) {
        self.init(hub: hub, makeCeremony: { () throws(PasskeyError) in
            // Discovery read in this run only (`passkeyBegin` went through `call`, which waits for it): never the
            // snapshot's.
            guard hub.documentVerified, let document = hub.document else { throw .invalidRelyingParty }
            return try appModel.makeCeremony(origin: hub.origin, document: document)
        }, forgetKeys: {
            appModel.env.forgetKeys(hub.origin, hub.document)
        })
    }
}

/// F5 «Ключи входа»: the person's passkeys, adding one, «Подключить устройство» and the device links that wait.
struct PasskeysView: View {
    let hub: ActiveHub
    /// Told when the count changed (F1 shows it).
    let onChange: () -> Void
    @Environment(AppModel.self) private var appModel
    @State private var model: PasskeysModel
    @State private var opened: Passkey?
    @State private var linking = false
    @State private var linksShown = false

    init(hub: ActiveHub, appModel: AppModel, onChange: @escaping () -> Void) {
        self.hub = hub
        self.onChange = onChange
        _model = State(initialValue: PasskeysModel(hub: hub, appModel: appModel))
    }

    var body: some View {
        List {
            if let pending = hub.livePendingRecovery {
                Section { PendingRecoveryBanner(pending: pending) }
            }
            if let passkeys = model.passkeys {
                Section {
                    ForEach(passkeys) { passkey in
                        Button { opened = passkey } label: { row(passkey) }
                            .foregroundStyle(.primary)
                    }
                } footer: {
                    Text(L.Family.passkeysFooter)
                }
                Section {
                    Button { Task { await add() } } label: {
                        HStack(spacing: 10) {
                            if model.adding { ProgressView() } else { Image(systemName: "plus.circle.fill") }
                            Text(L.Family.passkeyAdd)
                            Spacer(minLength: 0)
                        }
                        .contentShape(.rect)
                    }
                    .disabled(model.adding)
                    if model.offersDeviceLinks {
                        Button { linking = true } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "qrcode")
                                Text(L.Family.deviceLinkTitle)
                                Spacer(minLength: 0)
                            }
                            .contentShape(.rect)
                        }
                    }
                } footer: {
                    if model.offersDeviceLinks { Text(L.Family.deviceLinkFooter) }
                }
                if model.offersDeviceLinks, !liveLinks.isEmpty {
                    Section {
                        ForEach(liveLinks) { link in
                            linkRow(link)
                        }
                    } header: {
                        Text(L.Family.deviceLinkPending)
                    } footer: {
                        Text(L.Family.deviceLinkPendingFooter)
                    }
                }
            } else if let error = model.loadError {
                Section { CompactError(error: error) { Task { await model.load() } } }
            } else {
                Section { PlaceholderRows(count: 2) }
            }
        }
        .navigationTitle(Text(L.Family.passkeys))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .onHubRefresh { await model.load() }
        .task {
            await model.load()
            if FamilyDebug.has("passkey") { opened = model.passkeys?.first }
            if FamilyDebug.has("device-link") || FamilyDebug.has("device-link-expired") { linking = true }
        }
        .sheet(item: $opened) { passkey in
            PasskeySheet(model: model, passkey: passkey, only: (model.passkeys?.count ?? 0) <= 1, onChange: onChange)
        }
        .sheet(isPresented: $linking, onDismiss: { Task { await model.load() } }) {
            DeviceLinkSheet(hub: hub)
        }
        .errorAlert(Binding(get: { model.error }, set: { if $0 == nil { model.clearError() } }))
        .alert(Text(L.errorTitle), isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button(role: .cancel) {} label: { Text(L.ok) }
        } message: {
            if let message = model.message { Text(message) }
        }
    }

    private var liveLinks: [DeviceLink] { model.deviceLinks.filter { $0.expiresAt > .now } }

    private func add() async {
        if await model.add() {
            appModel.showToast(L.Family.passkeyAdded)
            onChange()
        }
    }

    private func row(_ passkey: Passkey) -> some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: Self.symbol(for: passkey))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: passkey.name)
                Text(verbatim: subtitle(passkey)).font(.footnote).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            RowChevron()
        }
        .contentShape(.rect)
    }

    /// A passkey that only claims to be the app's (its authenticator reported the app's id) is a hint, not proof: it
    /// gets the generic key glyph, never the app's own icon. Otherwise the name says what device it is.
    static func symbol(for passkey: Passkey) -> String {
        if passkey.app != nil { return "key.fill" }
        let name = passkey.name.lowercased()
        if name.contains("iphone") || name.contains("ipad") { return "faceid" }
        if name.contains("mac") { return "touchid" }
        return "key.fill"
    }

    private func subtitle(_ passkey: Passkey) -> String {
        let meta = passkey.lastUsedAt.map {
            String(localized: L.Family.passkeyMeta(AppFormat.day(passkey.createdAt), AppFormat.relative($0)))
        } ?? String(localized: L.Family.passkeyMetaNew(AppFormat.day(passkey.createdAt)))
        return AppFormat.join([passkey.app.flatMap { $0 == passkey.name ? nil : $0 }, meta])
    }

    private func linkRow(_ link: DeviceLink) -> some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: "link")
            VStack(alignment: .leading, spacing: 2) {
                Text(L.Family.deviceLinkRow)
                Text(L.Family.deviceLinkUntil(AppFormat.relative(link.expiresAt)))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            Button { revoke(link) } label: {
                Text(L.Family.inviteRevoke)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Color.dangerText)
                    .padding(.horizontal, 12)
                    .frame(minHeight: 32)
                    .background(Color(.tertiarySystemFill), in: .capsule)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text(L.Family.deviceLinkRevokeLabel(AppFormat.relative(link.expiresAt))))
        }
        .swipeActions {
            // Red, not the destructive role: that role deletes the row from the list at once, while the links still
            // hold it until the hub answers (and keep it if the hub refuses); the row goes when the list says so.
            Button { revoke(link) } label: { Text(L.Family.inviteRevoke) }
                .tint(.red)
        }
    }

    /// Withdraws the link; a failure shows the model's error and the list stays as the hub has it.
    private func revoke(_ link: DeviceLink) {
        Task {
            if await model.revoke(link) { appModel.showToast(L.Family.deviceLinkRevoked, haptic: .warning) }
        }
    }
}

// MARK: F6

/// F6: one passkey (a sheet): its name, and «Удалить» (never the only one).
struct PasskeySheet: View {
    let model: PasskeysModel
    let passkey: Passkey
    let only: Bool
    let onChange: () -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var appModel
    @State private var name: String
    @State private var confirmsRemoval = false
    @State private var busy = false
    @State private var error: (any Error)?

    init(model: PasskeysModel, passkey: Passkey, only: Bool, onChange: @escaping () -> Void) {
        self.model = model
        self.passkey = passkey
        self.only = only
        self.onChange = onChange
        _name = State(initialValue: passkey.name)
    }

    private var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField(text: $name) { Text(L.Family.passkeyName) }
                        .onChange(of: name) { _, new in
                            if new.count > 40 { name = String(new.prefix(40)) }
                        }
                } header: {
                    Text(L.Family.passkeyName)
                }
                Section {
                    Button(role: .destructive) { confirmsRemoval = true } label: {
                        HStack {
                            Spacer()
                            Text(L.Family.deleteButton)
                            Spacer()
                        }
                    }
                    .disabled(only || busy)
                } footer: {
                    if only { Text(L.Family.passkeyLast) }
                }
            }
            .navigationTitle(Text(verbatim: passkey.name))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button { Task { await save() } } label: { Text(L.Family.save) }
                        .disabled(trimmed.isEmpty || trimmed == passkey.name || busy)
                }
            }
            .confirmationDialog(Text(L.Family.passkeyRemoveConfirm(passkey.name)), isPresented: $confirmsRemoval,
                                titleVisibility: .visible) {
                Button(role: .destructive) { Task { await remove() } } label: { Text(L.Family.deleteButton) }
            } message: {
                if passkey.app != nil {
                    Text(L.Family.passkeyRemoveApp)
                } else {
                    Text(L.Family.passkeyRemoveText)
                }
            }
            .errorAlert($error)
        }
        .presentationDetents([.medium, .large])
    }

    private func save() async {
        busy = true
        defer { busy = false }
        do {
            try await model.rename(passkey, to: trimmed)
            dismiss()
            appModel.showToast(L.Family.saved)
            onChange()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    private func remove() async {
        busy = true
        defer { busy = false }
        do {
            try await model.remove(passkey)
            dismiss()
            appModel.showToast(L.Family.passkeyRemoved, haptic: .warning)
            onChange()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            await model.load()
            dismiss()
        } catch {
            self.error = error
        }
    }
}

// MARK: F7

/// F7's logic: the link is made as the sheet opens (the hub always asks for a step-up first).
@Observable
@MainActor
final class DeviceLinkModel {
    enum Phase {
        case making
        case link(CreatedLink)
        /// The hub refused: five links wait already (`limit`), or another error.
        case failed(HubError, limit: Bool)
    }

    let hub: ActiveHub
    private(set) var phase = Phase.making
    /// The step-up was cancelled: the sheet closes.
    private(set) var cancelled = false

    init(hub: ActiveHub) {
        self.hub = hub
    }

    func make() async {
        phase = .making
        do {
            phase = .link(try await hub.call(stepUp: L.Family.stepUpDeviceLink) { try await $0.createDeviceLink() })
        } catch is CancellationError {
            cancelled = true
        } catch let error as HubError {
            phase = .failed(error, limit: error.code == .conflict)
        } catch {
            phase = .failed(HubError(code: .other("unknown")), limit: false)
        }
    }
}

/// F7 «Подключить устройство» (a sheet): a one-time link and its QR code for another device of the same person.
struct DeviceLinkSheet: View {
    let hub: ActiveHub
    @Environment(\.dismiss) private var dismiss
    @State private var model: DeviceLinkModel

    init(hub: ActiveHub) {
        self.hub = hub
        _model = State(initialValue: DeviceLinkModel(hub: hub))
    }

    var body: some View {
        NavigationStack {
            Group {
                switch model.phase {
                case .making:
                    VStack(spacing: 12) {
                        ProgressView().controlSize(.large)
                        Text(L.Family.deviceLinkMaking).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                case .link(let link):
                    linkStep(link)
                case .failed(let error, let limit):
                    VStack(spacing: 16) {
                        Group {
                            if limit { Text(L.Family.deviceLinkLimit) } else { Text(verbatim: ErrorWords.text(for: error)) }
                        }
                        .multilineTextAlignment(.center)
                        Button { Task { await model.make() } } label: { Text(L.retry) }
                            .buttonStyle(.glass)
                            .opacity(limit ? 0 : 1)
                    }
                    .padding(24)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .navigationTitle(Text(L.Family.deviceLinkTitle))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.close) }
                }
            }
        }
        .presentationDetents([.large])
        .task { await model.make() }
        .onChange(of: model.cancelled) { _, cancelled in if cancelled { dismiss() } }
    }

    private func linkStep(_ link: CreatedLink) -> some View {
        TimelineView(.periodic(from: .now, by: 10)) { context in
            let now = FamilyDebug.has("device-link-expired") ? link.expiresAt.addingTimeInterval(1) : context.date
            ScrollView {
                VStack(spacing: 20) {
                    Text(L.Family.deviceLinkText)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    OneTimeLinkView(url: link.url, expiresAt: link.expiresAt, now: now,
                                    shareText: String(localized: L.Family.deviceLinkShareText),
                                    footnote: String(localized: L.Family.deviceLinkFootnote(hub.me?.person.name ?? "")),
                                    qrLabel: L.Family.deviceLinkQR)
                }
                .padding(.horizontal, 24)
                .padding(.vertical, 16)
            }
            .pinnedBottomBar {
                VStack(spacing: 10) {
                    if link.expiresAt <= now {
                        Button { Task { await model.make() } } label: {
                            Text(L.Family.deviceLinkNew).frame(maxWidth: .infinity, minHeight: 30)
                        }
                        .buttonStyle(.glass)
                        .controlSize(.large)
                    }
                    PrimaryButton(title: L.Family.done) { dismiss() }
                }
                .padding(.horizontal, 24)
                .padding(.bottom, 8)
            }
        }
    }
}
