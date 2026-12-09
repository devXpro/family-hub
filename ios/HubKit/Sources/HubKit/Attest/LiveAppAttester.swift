import Foundation
#if canImport(DeviceCheck)
import DeviceCheck
#endif

/// The real App Attest, on `DCAppAttestService`. Every build attests in production (the app's
/// `com.apple.developer.devicecheck.appattest-environment` entitlement says so).
public struct LiveAppAttester: AppAttester {
    public init() {}

    public var isSupported: Bool {
        #if canImport(DeviceCheck)
        DCAppAttestService.shared.isSupported
        #else
        false
        #endif
    }

    public func generateKey() async throws -> String {
        #if canImport(DeviceCheck)
        try await DCAppAttestService.shared.generateKey()
        #else
        throw AppAttestError.unsupported
        #endif
    }

    public func attestKey(_ keyID: String, clientDataHash: Data) async throws -> Data {
        #if canImport(DeviceCheck)
        try await DCAppAttestService.shared.attestKey(keyID, clientDataHash: clientDataHash)
        #else
        throw AppAttestError.unsupported
        #endif
    }
}
