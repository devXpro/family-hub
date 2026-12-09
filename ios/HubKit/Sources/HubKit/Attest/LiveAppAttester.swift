import Foundation
#if canImport(DeviceCheck)
import DeviceCheck
#endif

/// The real App Attest, on `DCAppAttestService`. TestFlight and App Store builds attest in production (Apple ignores
/// the environment entitlement there, and the app carries none); a build run from Xcode on a device attests in
/// development, which a hub accepts only with its development switch on. The simulator cannot attest.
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
