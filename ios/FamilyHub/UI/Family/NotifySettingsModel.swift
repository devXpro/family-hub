import Foundation
import HubKit
import Observation

/// Семья → «Уведомления и звонки», the logic (as the web's page): the services that notify with a switch per declared
/// kind, and the person's devices with «Звонить на это устройство», «Удалить» and, on this iPhone, the tests. Switches
/// are optimistic: they flip at once and flip back when the hub says no.
@Observable
@MainActor
final class NotifySettingsModel {
    let hub: ActiveHub
    let push: PushCenter
    /// The services' switches and the person's devices (`Screen.notify`).
    var settings: NotifySettings? { hub.data[.notify] }
    /// A write the hub refused: `errorAlert` shows it.
    var error: (any Error)?
    /// A test or «Получать на этом iPhone» is running.
    private(set) var busy = false

    init(hub: ActiveHub, push: PushCenter) {
        self.hub = hub
        self.push = push
    }

    func load() async {
        async let permission: Void = push.refreshPermission()
        await hub.data.refresh(.notify, maxAge: .zero)
        await permission
    }

    private func change(_ change: (inout NotifySettings) -> Void) { hub.data.change(.notify, change) }

    // MARK: What the page shows

    /// The hub sends pushes at all.
    var hubSends: Bool { settings?.push ?? (hub.document?.push == true) }

    /// This iPhone's device id on this hub, when the app made one.
    var thisDeviceID: String? { push.entry(for: hub)?.deviceID }

    /// The person's devices: this iPhone first, then by the last use.
    var devices: [PushDevice] {
        let this = thisDeviceID
        return (settings?.devices ?? []).sorted { a, b in
            if (a.id == this) != (b.id == this) { return a.id == this }
            return (a.lastUsedAt ?? .distantPast) > (b.lastUsedAt ?? .distantPast)
        }
    }

    func isThisDevice(_ device: PushDevice) -> Bool { device.id == thisDeviceID }

    /// The device is this iPhone's Apple Watch: an entry this iPhone registered for it.
    func isMyWatch(_ device: PushDevice) -> Bool {
        device.platform == .watchos && push.watch?.isMyWatch(device.id) == true
    }

    /// «Тестовый звонок» on this iPhone and on its watch.
    func offersTestCall(_ device: PushDevice) -> Bool { isThisDevice(device) || isMyWatch(device) }

    /// The tests a device's card offers, in order. This iPhone: a test call and, with an alert token, a test
    /// notification; its watch: a test call; another iPhone or watch: none. Another app's device (an Android phone, or
    /// a platform this app does not know) as on the web: both through its one push token (`alerts`), none without one.
    func testKinds(_ device: PushDevice) -> [NotifyKind] {
        guard device.platform.isApple else { return device.alerts ? [.call, .alert] : [] }
        if isThisDevice(device) { return device.alerts ? [.call, .alert] : [.call] }
        return isMyWatch(device) ? [.call] : []
    }

    /// «Звонить на это устройство» means something for the device, as on the web: an iPhone or a watch always; another
    /// app's device only with its push token (`alerts`).
    func showsRing(_ device: PushDevice) -> Bool { device.platform.isApple || device.alerts }

    /// The device's icon: an iPhone, a watch, or a plain phone for another app's device.
    static func symbol(_ platform: PushPlatform) -> String {
        switch platform {
        case .ios: "iphone"
        case .watchos: "applewatch"
        default: "smartphone"
        }
    }

    /// This iPhone is not among the hub's devices: «Получать на этом iPhone».
    var offersThisPhone: Bool { settings?.push == true && !(settings?.devices.contains { $0.id == thisDeviceID } ?? false) }

    /// The watch's device was removed here and a watch with the app is paired: «Получать звонки на Apple Watch».
    var offersWatch: Bool {
        settings?.push == true && !offersThisPhone && push.watch?.hasWatch == true
            && push.watch?.isOff(hub.origin) == true
    }

    /// The system does not let the app show notifications, while this iPhone is registered for them.
    var systemOff: Bool { push.permission == .denied && !offersThisPhone && settings?.push == true }

    // MARK: Switches

    /// A service's switch for one kind, optimistic.
    func set(_ module: NotifyModule, _ kind: NotifyKind, on: Bool) async {
        guard let before = settings?.modules.first(where: { $0.id == module.id }) else { return }
        var after = before
        switch kind {
        case .alert: after.alert = on
        case .call: after.call = on
        case .confirm: after.confirm = on
        }
        replace(after)
        do {
            try await hub.call(stepUp: L.Push.stepUpSwitches) {
                try await $0.setNotify(moduleID: module.id, alert: kind == .alert ? on : nil,
                                       call: kind == .call ? on : nil, confirm: kind == .confirm ? on : nil)
            }
        } catch {
            replace(before)
            if !(error is CancellationError) { self.error = error }
        }
    }

    private func replace(_ module: NotifyModule) {
        change { settings in
            if let i = settings.modules.firstIndex(where: { $0.id == module.id }) { settings.modules[i] = module }
        }
    }

    /// «Звонить на это устройство», optimistic.
    func setRing(_ device: PushDevice, _ on: Bool) async {
        replace(device.id) { $0.ring = on }
        do {
            let fresh = try await hub.call(stepUp: L.Push.stepUpDevices) { try await $0.setDeviceRing(id: device.id, ring: on) }
            replace(device.id) { $0 = fresh }
        } catch {
            replace(device.id) { $0.ring = device.ring }
            if !(error is CancellationError) { self.error = error }
        }
    }

    /// «Удалить»: the device goes from the hub; this iPhone's own entry is forgotten too, and the app does not register
    /// it there again until the person turns it on. A device already gone is taken off the list.
    func remove(_ device: PushDevice) async throws {
        do {
            try await hub.call(stepUp: L.Push.stepUpDevices) { try await $0.deleteDevice(id: device.id) }
        } catch let error as HubError where error.code == .notFound {
        }
        if isThisDevice(device) {
            await push.turnOff(hub.origin)
        } else if isMyWatch(device) {
            push.turnOffWatch(hub.origin)
        }
        change { $0.devices.removeAll { $0.id == device.id } }
    }

    /// «Тестовый звонок» or «Тестовое уведомление» to this iPhone (or `device`: its watch, another app's device).
    func test(_ kind: NotifyKind, on device: PushDevice? = nil) async throws {
        guard let id = device?.id ?? thisDeviceID else { return }
        busy = true
        defer { busy = false }
        _ = try await hub.call { try await $0.testDevice(id: id, kind: kind) }
    }

    /// «Получать звонки на Apple Watch»: the watch is registered again (it shows here once it has told this iPhone its
    /// new entry), then the page reads again.
    func turnOnWatch() async {
        busy = true
        await push.turnOnWatch(hub.origin)
        await load()
        busy = false
    }

    /// «Получать на этом iPhone»: registers it (after «Не сейчас», the whole «Разрешить»), then reads the page again.
    func turnOnThisPhone() async {
        busy = true
        await push.turnOn(hub)
        await load()
        busy = false
    }

    private func replace(_ id: String, _ change: (inout PushDevice) -> Void) {
        self.change { settings in
            if let i = settings.devices.firstIndex(where: { $0.id == id }) { change(&settings.devices[i]) }
        }
    }
}
