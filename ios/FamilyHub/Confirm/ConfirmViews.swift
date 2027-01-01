import HubKit
import SwiftUI

/// The pending banner over the tabs (docs/PUSH.md, "Session routes"): the newest open confirmation waiting for the
/// person on the active hub, its service and title; a tap opens its sheet, with a spinner in the chevron's place while it
/// is read. Read with the launch, before the tabs are drawn, then every 20 s while the app is in front, when the hub
/// answers again and after a sheet closes.
struct ConfirmBanner: View {
    @Environment(AppModel.self) private var model
    @Environment(ActiveHub.self) private var hub
    /// The request that was tapped is on its way.
    @State private var opening = false

    var body: some View {
        let confirms = model.push.confirms
        // A confirmation open in a form's sheet is on screen already: the banner leaves it out.
        let pending = confirms.pendingOrigin == hub.origin
            ? confirms.pending.filter { $0.id != confirms.shownInPlace } : []
        Group {
            if let first = pending.first {
                Button { Task { await open(first) } } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "checkmark.shield.fill")
                            .font(.title3)
                            .foregroundStyle(Color.accentColor)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L.Confirm.banner).font(.subheadline.weight(.semibold))
                            Text(verbatim: "\(ConfirmRequest.moduleLabel(first.moduleName, module: first.module)): \(first.title)")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                        Spacer(minLength: 4)
                        if pending.count > 1 {
                            Text(verbatim: "+\(pending.count - 1)")
                                .font(.footnote.weight(.semibold).monospacedDigit())
                                .padding(.horizontal, 8)
                                .padding(.vertical, 3)
                                .background(Capsule().fill(Color.accentColor.opacity(0.15)))
                        }
                        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                            .opacity(opening ? 0 : 1)
                            .overlay { if opening { ProgressView().controlSize(.small) } }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 18))
                .padding(.horizontal, 12)
                .padding(.top, 4)
                .accessibilityIdentifier("confirm.banner")
                .transition(.move(edge: .top).combined(with: .opacity))
            }
        }
        .task(id: hub.origin) { await pace(every: .seconds(20)) { await confirms.refreshPending(hub) } }
        .onHubRefresh { await confirms.refreshPending(hub) }
        .onChange(of: confirms.sheet == nil) { _, closed in
            if closed { Task { await confirms.refreshPending(hub) } }
        }
    }

    private func open(_ pending: PendingConfirm) async {
        guard !opening else { return }
        opening = true
        defer { opening = false }
        let confirms = model.push.confirms
        await confirms.open(pending, on: hub, device: confirms.entry(for: hub)?.deviceID)
    }
}

/// «Notifications and calls» → «Confirmations» (a hub whose discovery says `confirm`): turn confirmations on for this
/// iPhone (one Face ID makes its Secure Enclave keys, which go with the device's registration), then its signing
/// key's fingerprint, «Trusted receivers» and «Make New Keys».
struct ConfirmSettingsSection: View {
    let hub: ActiveHub
    /// This iPhone takes the hub's notifications (registered there).
    let registered: Bool
    /// Reads the page again (the hub lists the keys it took).
    let reload: () async -> Void
    /// The fingerprint the hub lists for this iPhone's signing key, when it lists one.
    let hubFingerprint: String?
    @Environment(AppModel.self) private var model
    @State private var busy = false
    @State private var resetting = false
    @State private var error: (any Error)?
    @State private var version = 0

    var body: some View {
        let confirms = model.push.confirms
        let record = version >= 0 ? confirms.record(for: hub) : nil
        Section {
            if !registered {
                Text(L.Confirm.needsPush).foregroundStyle(.secondary)
            } else if let record {
                LabeledContent {
                    Text(verbatim: record.signFingerprint)
                        .font(.callout.monospaced())
                        .accessibilityIdentifier("confirm.settings.fingerprint")
                } label: {
                    Text(L.Confirm.thisPhone)
                }
                NavigationLink {
                    TrustedReceiversView(hub: hub)
                } label: {
                    Label { Text(L.Confirm.receivers) } icon: { Image(systemName: "person.badge.shield.checkmark") }
                }
                .accessibilityIdentifier("confirm.settings.receivers")
                Button(role: .destructive) { resetting = true } label: {
                    Text(L.Confirm.reset).foregroundStyle(Color.dangerText)
                }
                .disabled(busy)
            } else {
                Button { Task { await enable() } } label: {
                    HStack {
                        Label { Text(L.Confirm.turnOn) } icon: { Image(systemName: "faceid") }
                        if busy { Spacer(); ProgressView() }
                    }
                }
                .disabled(busy)
                .accessibilityIdentifier("confirm.settings.on")
            }
        } header: {
            Text(L.Confirm.section)
        } footer: {
            if registered {
                Text(record == nil ? L.Confirm.offFooter : L.Confirm.onFooter)
            }
        }
        .confirmationDialog(Text(L.Confirm.resetConfirm), isPresented: $resetting, titleVisibility: .visible) {
            Button(role: .destructive) { Task { await enable() } } label: { Text(L.Confirm.reset) }
        } message: {
            Text(L.Confirm.resetText)
        }
        .errorAlert($error)
    }

    private func enable() async {
        let push = model.push
        guard let target = push.target(hub) else { return }
        busy = true
        defer { busy = false }
        do {
            try await push.confirms.enable(hub, registrar: push.registrar, target: target)
            await reload()
            version += 1
            let mine = push.confirms.record(for: hub)?.signFingerprint
            if mine != nil, hubFingerprint == mine {
                model.showToast(L.Confirm.enabled, symbol: "checkmark.shield.fill")
            } else {
                model.showToast(L.Confirm.notRegistered, symbol: "exclamationmark.triangle.fill", haptic: .warning)
            }
        } catch DeviceKeyError.cancelled {
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

/// «Trusted receivers»: per service, each receiver this iPhone trusted on the hub, its fingerprint and since when,
/// with «Forget» (it is asked about again next time).
struct TrustedReceiversView: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var model
    @State private var forgetting: ReceiverPin?
    /// Grows with a change of the pins: they are read again (from the Keychain, in the frame that draws them).
    @State private var version = 0

    var body: some View {
        let pins = version >= 0 ? model.push.confirms.pins(hub.origin) : []
        List {
            if pins.isEmpty {
                Section { Text(L.Confirm.receiversNone).foregroundStyle(.secondary) }
            }
            ForEach(modules(pins), id: \.self) { module in
                Section {
                    ForEach(pins.filter { $0.module == module }) { pin in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(verbatim: pin.name).font(.headline)
                            Text(verbatim: pin.fingerprint).font(.callout.monospaced())
                            Text(L.Confirm.since(pin.pinnedAt.formatted(date: .abbreviated, time: .omitted)))
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                        .swipeActions(edge: .trailing) {
                            Button(role: .destructive) { forgetting = pin } label: { Text(L.Confirm.forget) }
                        }
                        .contextMenu {
                            Button(role: .destructive) { forgetting = pin } label: { Text(L.Confirm.forget) }
                        }
                        .accessibilityIdentifier("confirm.pin.\(pin.receiver)")
                    }
                } header: {
                    Text(verbatim: name(of: module))
                }
            }
        }
        .navigationTitle(Text(L.Confirm.receivers))
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(Text(L.Confirm.forgetConfirm(forgetting?.name ?? "")), isPresented: forgettingShown,
                            titleVisibility: .visible, presenting: forgetting) { pin in
            Button(role: .destructive) {
                withAnimation(.calmChange) {
                    model.push.confirms.forget(pin)
                    version += 1
                }
            } label: {
                Text(L.Confirm.forget)
            }
        } message: { _ in
            Text(L.Confirm.forgetText)
        }
    }

    private func modules(_ pins: [ReceiverPin]) -> [String] {
        var seen = Set<String>()
        return pins.map(\.module).filter { seen.insert($0).inserted }
    }

    private func name(of module: String) -> String {
        hub.data[.account]?.modules.first { $0.id == module }?.name ?? module
    }

    private var forgettingShown: Binding<Bool> {
        Binding(get: { forgetting != nil }, set: { if !$0 { forgetting = nil } })
    }
}
