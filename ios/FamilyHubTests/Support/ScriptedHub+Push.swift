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

    func setNotify(moduleID: String, alert: Bool?, call: Bool?) async throws {
        intercept("setNotify")
        try check("setNotify")
        try await base.setNotify(moduleID: moduleID, alert: alert, call: call)
    }
}
