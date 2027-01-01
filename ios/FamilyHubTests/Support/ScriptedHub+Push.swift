import Foundation
import HubKit
@testable import FamilyHub

// The device and switch calls of docs/PUSH.md, scripted like the rest (`ScriptedHub.fail`).
extension ScriptedHub {
    func registerDevice(id: String, _ registration: DeviceRegistration) async throws -> DeviceRegistered {
        intercept("registerDevice")
        try check("registerDevice")
        await gate("registerDevice")
        return try await base.registerDevice(id: id, registration)
    }

    func devices() async throws -> [PushDevice] {
        intercept("devices")
        try check("devices")
        return try await base.devices()
    }

    func setDeviceRing(id: String, ring: Bool) async throws -> PushDevice {
        intercept("setDeviceRing")
        try check("setDeviceRing")
        return try await base.setDeviceRing(id: id, ring: ring)
    }

    func deleteDevice(id: String) async throws {
        intercept("deleteDevice")
        try check("deleteDevice")
        await gate("deleteDevice")
        try await base.deleteDevice(id: id)
    }

    func testDevice(id: String, kind: NotifyKind) async throws -> String {
        intercept("testDevice")
        try check("testDevice")
        return try await base.testDevice(id: id, kind: kind)
    }

    func notifySettings() async throws -> NotifySettings {
        intercept("notifySettings")
        try check("notifySettings")
        return try await base.notifySettings()
    }

    func setNotify(moduleID: String, alert: Bool?, call: Bool?, confirm: Bool?) async throws {
        intercept("setNotify")
        try check("setNotify")
        try await base.setNotify(moduleID: moduleID, alert: alert, call: call, confirm: confirm)
    }

    func tabPins() async throws -> [TabPin] {
        intercept("tabPins")
        try check("tabPins")
        return try await base.tabPins()
    }

    func setTabPin(moduleID: String, pinned: Bool) async throws {
        intercept("setTabPin")
        try check("setTabPin")
        await gate("setTabPin")
        try await base.setTabPin(moduleID: moduleID, pinned: pinned)
    }

    func openLive(moduleID: String, session: String) async throws -> any LiveConnection {
        intercept("openLive")
        await gate("openLive")
        try check("openLive")
        if let liveLine { return liveLine }
        return try await base.openLive(moduleID: moduleID, session: session)
    }

    func pendingConfirms() async throws -> [PendingConfirm] {
        intercept("pendingConfirms")
        try check("pendingConfirms")
        return try await base.pendingConfirms()
    }

    func confirmDocument(id: String, device: String?) async throws -> ConfirmDocument {
        intercept("confirmDocument")
        try check("confirmDocument")
        return try await base.confirmDocument(id: id, device: device)
    }

    func denyConfirm(id: String) async throws {
        intercept("denyConfirm")
        try check("denyConfirm")
        try await base.denyConfirm(id: id)
    }
}
