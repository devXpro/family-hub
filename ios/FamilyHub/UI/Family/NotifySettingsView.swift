import HubKit
import SwiftUI

/// Семья → «Уведомления и звонки»: when the system has notifications off, a row to its settings; each service that
/// notifies with its declared switches; «Мои устройства» with ring, remove and, on this iPhone, the tests.
struct NotifySettingsView: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var appModel
    @Environment(\.openURL) private var openURL
    @State private var model: NotifySettingsModel
    @State private var removing: PushDevice?

    init(hub: ActiveHub, push: PushCenter) {
        self.hub = hub
        _model = State(initialValue: NotifySettingsModel(hub: hub, push: push))
    }

    var body: some View {
        @Bindable var model = model
        // The system's permission decides whether a card stands on top: looked at with the hub's answer.
        WholeScreen(screen: .notify, also: { [push = model.push] in await push.refreshPermission() },
                    knowsAlso: model.push.knowsPermission) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars:
                    Section { BarRows(count: 3, seed: 1) } header: { BarHeader() }
                    Section { BarRows(count: 2, seed: 3) }
                case .whole:
                    if model.hubSends {
                        content
                    } else {
                        Section { Text(L.Push.hubOff).foregroundStyle(.secondary) }
                    }
                }
            }
        }
        .navigationTitle(Text(L.Push.title))
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(Text(L.Push.removeConfirm), isPresented: removingShown, titleVisibility: .visible,
                            presenting: removing) { device in
            Button(role: .destructive) { Task { await remove(device) } } label: { Text(L.Push.remove) }
        } message: { _ in
            Text(L.Push.removeText)
        }
        .errorAlert($model.error)
    }

    @ViewBuilder private var content: some View {
        if model.systemOff {
            Section {
                Button { openURL(URL(string: UIApplication.openNotificationSettingsURLString)!) } label: {
                    HStack {
                        TileRow(symbol: "bell.slash.fill", color: .red, title: L.Push.systemOff)
                        RowChevron()
                    }
                }
                .foregroundStyle(.primary)
            } footer: {
                Text(L.Push.systemOffFooter)
            }
        }
        services
        devices
        if hub.document?.confirm == true {
            ConfirmSettingsSection(hub: hub, registered: !model.offersThisPhone && model.thisDeviceID != nil,
                                   reload: { await model.load() },
                                   hubFingerprint: model.devices.first { model.isThisDevice($0) }?.keys?.sign)
        }
    }

    // MARK: Services

    @ViewBuilder private var services: some View {
        let modules = model.settings?.modules ?? []
        if modules.isEmpty {
            Section {
                Text(L.Push.servicesNone).foregroundStyle(.secondary)
            } header: {
                Text(L.Push.services)
            }
        } else {
            ForEach(Array(modules.enumerated()), id: \.element.id) { index, module in
                Section {
                    AdaptiveHStack(spacing: 12) {
                        ModuleTileView(id: module.id, size: .list)
                        Text(verbatim: hub.moduleName(module.id, fallback: module.name)).font(.headline).nameText()
                        Spacer(minLength: 0)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityAddTraits(.isHeader)
                    if module.declares(.alert) {
                        Toggle(isOn: binding(module, .alert)) { Text(L.Push.alerts) }
                    }
                    if module.declares(.call) {
                        Toggle(isOn: binding(module, .call)) { Text(L.Push.calls) }
                    }
                    if module.declares(.confirm) {
                        Toggle(isOn: binding(module, .confirm)) {
                            Text(L.Push.confirms)
                            Text(L.Push.confirmsHint)
                        }
                        .accessibilityIdentifier("push.confirms.\(module.id)")
                    }
                } header: {
                    if index == 0 { Text(L.Push.services) }
                } footer: {
                    if index == modules.count - 1 { Text(L.Push.servicesFooter) }
                }
            }
        }
    }

    private func binding(_ module: NotifyModule, _ kind: NotifyKind) -> Binding<Bool> {
        Binding(get: {
            let current = model.settings?.modules.first { $0.id == module.id } ?? module
            return switch kind {
            case .alert: current.alert
            case .call: current.call
            case .confirm: current.confirm
            }
        }, set: { on in
            Task { await model.set(module, kind, on: on) }
        })
    }

    // MARK: Devices

    @ViewBuilder private var devices: some View {
        let devices = model.devices
        if model.offersThisPhone {
            Section {
                Button { Task { await model.turnOnThisPhone() } } label: {
                    HStack {
                        TileRow(symbol: "bell.badge.fill", color: Color(tile: .blue), title: L.Push.thisPhoneOn)
                        if model.busy { ProgressView() }
                    }
                }
                .foregroundStyle(.primary)
                .disabled(model.busy)
            } header: {
                Text(L.Push.devices)
            } footer: {
                Text(L.Push.thisPhoneOff)
            }
        } else if devices.isEmpty {
            Section {
                Text(L.Push.devicesNone).foregroundStyle(.secondary)
            } header: {
                Text(L.Push.devices)
            }
        }
        ForEach(Array(devices.enumerated()), id: \.element.id) { index, device in
            Section {
                deviceRow(device)
                if model.showsRing(device) {
                    Toggle(isOn: Binding(get: { model.devices.first { $0.id == device.id }?.ring ?? device.ring },
                                         set: { on in Task { await model.setRing(device, on) } })) {
                        Text(L.Push.ring)
                    }
                }
                let tests = model.testKinds(device)
                if tests.contains(.call) {
                    Button { Task { await test(.call, on: device) } } label: {
                        Label { Text(L.Push.testCall) } icon: { Image(systemName: "phone.arrow.down.left") }
                    }
                    .disabled(model.busy)
                }
                if tests.contains(.alert) {
                    Button { Task { await test(.alert, on: device) } } label: {
                        Label { Text(L.Push.testAlert) } icon: { Image(systemName: "bell") }
                    }
                    .disabled(model.busy)
                }
                Button(role: .destructive) { removing = device } label: {
                    Text(L.Push.remove).foregroundStyle(Color.dangerText)
                }
            } header: {
                if index == 0, !model.offersThisPhone { Text(L.Push.devices) }
            }
        }
        if model.offersWatch {
            Section {
                Button { Task { await model.turnOnWatch() } } label: {
                    HStack {
                        TileRow(symbol: "applewatch", color: Color(tile: .blue), title: L.Push.watchOn)
                        if model.busy { ProgressView() }
                    }
                }
                .foregroundStyle(.primary)
                .disabled(model.busy)
            } footer: {
                Text(L.Push.watchOff)
            }
        }
    }

    private func deviceRow(_ device: PushDevice) -> some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: NotifySettingsModel.symbol(device.platform), color: Color(tile: .blue))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: device.name)
                subtitle(device)
                    .font(.footnote)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
    }

    /// «Это устройство · последняя активность 2 ч назад»: the first words in the accent colour.
    private func subtitle(_ device: PushDevice) -> Text {
        let active = device.lastUsedAt.map { String(localized: L.Push.lastActive(AppFormat.relative($0))) }
        guard model.isThisDevice(device) else {
            return Text(verbatim: active ?? "").foregroundStyle(.secondary)
        }
        var line = AttributedString(String(localized: L.Push.thisDevice))
        line.foregroundColor = Color.accentColor
        line.inlinePresentationIntent = .stronglyEmphasized
        if let active {
            var rest = AttributedString(" · \(active)")
            rest.foregroundColor = Color.secondary
            line += rest
        }
        return Text(line)
    }

    private var removingShown: Binding<Bool> {
        Binding(get: { removing != nil }, set: { if !$0 { removing = nil } })
    }

    private func remove(_ device: PushDevice) async {
        do {
            try await model.remove(device)
            appModel.showToast(L.Push.removed, haptic: .warning)
        } catch is CancellationError {
        } catch {
            model.error = error
        }
    }

    private func test(_ kind: NotifyKind, on device: PushDevice? = nil) async {
        // The demo has no push service behind it: nothing would arrive.
        if appModel.isDemo {
            appModel.explainDemo(L.Demo.cantNotify)
            return
        }
        do {
            try await model.test(kind, on: device)
            appModel.showToast(kind == .call ? L.Push.testCallSent : L.Push.testAlertSent,
                               symbol: kind == .call ? "phone.fill" : "bell.fill")
        } catch is CancellationError {
        } catch {
            model.error = error
        }
    }
}
